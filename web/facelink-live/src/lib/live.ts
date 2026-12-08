import { components, links, measurements, metrics, stages } from './contracts'
import type { Component, Metrics, Observer, Session, Snapshot, Stage, SystemEvent, TelemetryAdapter } from './contracts'

const record = (value: unknown): Record<string, unknown> =>
  value && typeof value === 'object' && !Array.isArray(value) ? value as Record<string, unknown> : {}
const safeRef = (value: unknown) => typeof value === 'string' && /^[a-zA-Z0-9_-]{1,64}$/.test(value) ? value : undefined
const date = (value: unknown) => typeof value === 'string' && /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,3})?Z$/.test(value) && Number.isFinite(Date.parse(value)) ? value : undefined
const number = (value: unknown, min: number, max: number) =>
  typeof value === 'number' && Number.isFinite(value) && value >= min && value <= max ? value : undefined
const isStage = (value: unknown): value is Stage => typeof value === 'string' && Object.hasOwn(stages, value)
const isComponent = (value: unknown): value is Component => components.some(component => component === value)

function parseMetrics(value: unknown): Metrics {
  const input = record(value)
  return Object.fromEntries(metrics.flatMap(key => {
    const n = number(input[key], 0, 1e9)
    return n !== undefined && Number.isInteger(n) ? [[key, n]] : []
  }))
}

function parseSession(value: unknown): Session | undefined {
  const input = record(value)
  const ref = safeRef(input.ref), startedAt = date(input.startedAt)
  if (ref && startedAt && typeof input.open === 'boolean') return {
    ref, startedAt, expiresAt:date(input.expiresAt), open: input.open, registeredStudents: number(input.registeredStudents, 0, 1e6),
    attendanceCount: number(input.attendanceCount, 0, 1e6),
  }
}

export function parseSnapshot(value: unknown): Snapshot | undefined {
  const input = record(value), asOf = date(input.asOf)
  if (!asOf || Math.abs(Date.now() - Date.parse(asOf)) > 45_000) return
  const raw = record(input.states)
  const states: Snapshot['states'] = {}
  for (const component of components) {
    const stage = raw[component]
    if (isStage(stage) && stages[stage][0] === component
      && (component !== 'device' || stage === 'device_offline' || number(input.deviceLastSeenAgeSec, 0, 45) !== undefined)) states[component] = stage
  }
  const counters = parseMetrics(input.metrics)
  if (number(input.deviceLastSeenAgeSec, 0, 45) === undefined) delete counters.connectedDevices
  const age = number(input.deviceLastSeenAgeSec, 0, 45)
  const deviceExpiresAt = age === undefined ? undefined : Date.parse(asOf) + (45 - age) * 1000
  const backendReadiness = states.go === 'backend_ready' ? 'ready' : states.go === 'backend_offline' ? 'offline' : undefined
  return { asOf, deviceExpiresAt, backendReadiness, metrics: counters, states, session: parseSession(input.session), lastEventId: safeRef(input.lastEventId) }
}

export function parseEvent(value: unknown): SystemEvent | undefined {
  const input = record(value)
  const id = safeRef(input.id), at = date(input.at), stage = input.stage
  if (!id || !at || !isStage(stage) || Date.parse(at) > Date.now() + 5_000) return
  const source = input.from
  const from = isComponent(source) && links.some(([a,b]) => a === source && b === stages[stage][0]) ? source : undefined
  const raw = record(input.values)
  const values = Object.fromEntries(Object.entries(measurements).flatMap(([key,[min,max]]) => {
    const n = number(raw[key], min, max)
    return n === undefined ? [] : [[key,n]]
  }))
	if (values.lastSeenAgeSec !== undefined && Date.now() - Date.parse(at) + values.lastSeenAgeSec * 1000 > 45_000) delete values.lastSeenAgeSec
  if (stage === 'device_online' && values.lastSeenAgeSec === undefined) return
  const role = input.role === 'student' || input.role === 'lecturer' || input.role === 'admin' ? input.role : undefined
  const counters = parseMetrics(input.metrics)
  if (stage !== 'committed') delete counters.attendanceRecorded
  if (values.lastSeenAgeSec === undefined && stage !== 'device_offline') delete counters.connectedDevices
  return { id, at, stage, from, values, role, durationMs: number(input.durationMs, 0, 600000),
    correlation: safeRef(input.correlation), session: safeRef(input.session), sessionState: parseSession(input.sessionState),
    metrics: counters }
}

class HttpFailure extends Error {
  constructor(readonly status: number, readonly retryAfter: number) { super('Telemetry request failed') }
}
const delay = (ms: number, signal: AbortSignal) => new Promise<void>(resolve => {
  if (signal.aborted) return resolve()
  const done = () => { clearTimeout(timer); signal.removeEventListener('abort', done); resolve() }
  const timer = setTimeout(done, ms)
  signal.addEventListener('abort', done, { once: true })
})

export class LiveAdapter implements TelemetryAdapter {
  constructor(private readonly base: string, private readonly enabled: boolean) {}

  private origin() {
    const url = new URL(this.base)
    if (url.protocol !== 'https:' || url.username || url.password || url.pathname !== '/' || url.search || url.hash) throw new Error('Invalid telemetry origin.')
    return url.origin
  }

  private async account(path:string, data:object, signal?:AbortSignal) {
    if (!this.enabled) throw new Error('Live access is unavailable.')
    let response:Response
    try {
      response = await fetch(new URL('/api/v1/live/'+path,this.origin()),{
        method:'POST', credentials:'include', cache:'no-store', redirect:'error',
        headers:{'Content-Type':'application/json','Accept':'application/json'},
        body:JSON.stringify(data), signal:signal ? AbortSignal.any([signal,AbortSignal.timeout(12000)]) : AbortSignal.timeout(12000),
      })
    } catch { throw new Error('Could not reach the account service. Try again.') }
    if (response.status === 429) throw new Error('Too many attempts. Try again shortly.')
    if (!response.ok) throw new Error(response.status >= 500 ? 'Account service unavailable. Try again.' : 'The request could not be verified. Check your details and try again.')
    return response
  }
  async requestCode(email:string, signal:AbortSignal) {
    const response = await this.account('otp/request',{email},signal)
    const id = record(record(await response.json()).data).challenge_id
    if (typeof id !== 'string' || !/^[a-f0-9-]{36}$/i.test(id)) throw new Error('The account service returned an invalid challenge.')
    return id
  }
  async verifyCode(challenge_id:string,code:string,signal:AbortSignal) {
    await this.account('otp/verify',{challenge_id,code},signal)
  }
  async logout() { await this.account('logout',{}) }

  async start(observer: Observer, signal: AbortSignal) {
    if (!this.enabled) { observer.status('unavailable'); return }
    let origin: string
    try {
      origin = this.origin()
    } catch { observer.status('error'); return }

    let backoff = 1000
    let cursor: string | undefined
    const seen = new Set<string>()
    while (!signal.aborted) {
      observer.status('connecting')
      const attempt = new AbortController()
      const requestSignal = AbortSignal.any([signal, attempt.signal])
      let expired = false
      const expire = () => { expired = true; attempt.abort() }
      let timeout = setTimeout(expire, 12_000)
      const request = async (path: string, accept: string, resume?: string) => {
        const headers = { Accept: accept, ...(resume && { 'Last-Event-ID': resume }) }
        const response = await fetch(new URL(path, origin), { headers, signal: requestSignal, credentials: 'include', cache: 'no-store', redirect: 'error' })
        if (!response.ok) throw new HttpFailure(response.status,Number(response.headers.get('Retry-After')) || 0)
        if (!response.headers.get('content-type')?.startsWith(accept)) throw new Error('Unexpected telemetry response')
        return response
      }
      try {
        const snapshotResponse = await request('/api/v1/live/status', 'application/json')
        const rawSnapshot = await readSnapshot(snapshotResponse)
        const snapshot = parseSnapshot(JSON.parse(rawSnapshot))
        if (!snapshot) throw new Error('Invalid or stale snapshot')
        cursor = cursor ?? snapshot.lastEventId
        const stream = await request('/api/v1/live/events', 'text/event-stream', cursor)
        if (signal.aborted) return
        if (!stream.body) throw new Error('Missing event stream')
        observer.snapshot(snapshot)
        observer.status('connected')
        const reader = stream.body.pipeThrough(new TextDecoderStream()).getReader()
        const heartbeat = () => { clearTimeout(timeout); timeout = setTimeout(expire, 45_000); backoff = 1000 }
        heartbeat()
        let buffer = ''
        try {
          for (;;) {
            const { value, done } = await reader.read()
            if (done || signal.aborted) break
            buffer += value
            for (;;) {
              const boundary = /\r?\n\r?\n/.exec(buffer)
              if (!boundary) break
              if (boundary.index > 16384) throw new Error('Event limit')
              const frame = buffer.slice(0, boundary.index)
              buffer = buffer.slice(boundary.index + boundary[0].length)
              if (frame.startsWith(':')) { heartbeat(); continue }
              const lines = frame.split(/\r?\n/)
              if (lines.includes('event: heartbeat')) { heartbeat(); continue }
              if (!lines.includes('event: telemetry')) continue
              const data = lines.filter(line => line.startsWith('data:')).map(line => line.slice(5).trimStart()).join('\n')
              let event: SystemEvent | undefined
              try { event = parseEvent(JSON.parse(data)) } catch { continue }
              if (!event || lines.find(line => line.startsWith('id:'))?.slice(3).trim() !== event.id) continue
              heartbeat()
              cursor = event.id
              if (seen.has(event.id)) continue
              seen.add(event.id)
              if (seen.size > 500) seen.delete(seen.values().next().value!)
              observer.event(event)
            }
            if (buffer.length > 16384) throw new Error('Event buffer limit')
          }
        } finally {
          void reader.cancel().catch(() => {})
          reader.releaseLock()
        }
        if (!signal.aborted) observer.status('offline')
      } catch (error) {
        if (signal.aborted) return
        if (error instanceof HttpFailure && (error.status === 401 || error.status === 403)) {
          observer.status('unauthorized'); return
        }
        if (error instanceof HttpFailure && error.status === 409) cursor = undefined
        if (error instanceof HttpFailure && error.status === 429) backoff = Math.min(60_000,Math.max(backoff,error.retryAfter * 1000))
        if (error instanceof HttpFailure && error.status === 404) { observer.status('unavailable'); return }
        observer.status(expired ? 'stale' : error instanceof TypeError || (error instanceof HttpFailure && error.status >= 500) ? 'offline' : 'error')
      } finally { clearTimeout(timeout); attempt.abort() }
      await delay(backoff, signal)
      backoff = Math.min(backoff * 2, 30_000)
    }
  }
}



async function readSnapshot(response: Response): Promise<string> {
  if (!response.body) throw new Error('Missing snapshot body')
  const reader = response.body.getReader()
  const decoder = new TextDecoder()
  let size = 0
  let body = ''
  try {
    for (;;) {
      const { value, done } = await reader.read()
      if (done) return body + decoder.decode()
      size += value.byteLength
      if (size > 32_768) throw new Error('Snapshot limit')
      body += decoder.decode(value, { stream:true })
    }
  } finally {
    void reader.cancel().catch(() => {})
    reader.releaseLock()
  }
}
