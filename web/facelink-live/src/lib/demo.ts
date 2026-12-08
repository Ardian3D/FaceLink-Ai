import type { Metrics, Snapshot, Stage, SystemEvent } from './contracts'

type Step = Omit<SystemEvent, 'id' | 'at' | 'correlation' | 'session'>
const session = { ref: 'demo-class-01', startedAt: '', open: true, registeredStudents: 24, attendanceCount: 8 }
const opening: Step[] = [{ stage: 'session_open', from: 'users', metrics: { activeSessions: 1 }, role: 'lecturer', sessionState: session }]
const device: Step[] = [{ stage: 'device_online', metrics: { connectedDevices: 1 }, values: { lastSeenAgeSec: 0 } }]
const capture: Step[] = [
  { stage: 'armed', from: 'session' }, { stage: 'capture', from: 'device', durationMs: 83, values: { width: 640, height: 480, jpegBytes: 36422 } },
  { stage: 'upload', from: 'device', durationMs: 126, values: { uploadPercent: 100 } },
  { stage: 'request_validated', durationMs: 14 },
]
const detected: Step = { stage: 'detected', from: 'go', durationMs: 42, values: { faceCount: 1, confidence: 0.94, boxX: 0.29, boxY: 0.2, boxWidth: 0.43, boxHeight: 0.59 } }
const validated: Step[] = [
  detected, { stage: 'matched', from: 'yunet', durationMs: 26, values: { similarity: 0.71, threshold: 0.55 } },
  { stage: 'identity_confirmed', from: 'sface', durationMs: 11 },
]
const push: Step[] = [
  { stage: 'push_queued', from: 'sqlite', role: 'student' },
  { stage: 'push_accepted', role: 'student', durationMs: 58 },
  { stage: 'push_received', from: 'fcm', role: 'student' },
]
const otp: Step[] = [{ stage: 'otp_requested', role: 'student' }, { stage: 'otp_request_accepted' }, { stage: 'otp_dispatched', from: 'go' }]
const failure = (stage: Stage, from?: Step['from']): Step => ({ stage, from, metrics: { errors: 1 } })
const commit: Step = { stage: 'committed', from: 'go', durationMs: 8, metrics: { attendanceRecorded: 9 }, sessionState: { ...session, attendanceCount: 9 } }

export const scenarios: { label: string; steps: Step[] }[] = [
  { label: 'Successful attendance', steps: [...opening, ...device, ...capture, ...validated, commit, ...push] },
  { label: 'Lecturer opens session', steps: opening },
  { label: 'Student login', steps: [{ stage: 'login', role: 'student', metrics: { activeUsers: 4, authenticatedSessions: 6 } }] },
  { label: 'OTP success', steps: [...otp, { stage: 'otp_accepted' }, { stage: 'otp_delivered' }] },
  { label: 'OTP failure', steps: [...otp, failure('otp_failed', 'go')] },
  { label: 'ESP32 online', steps: device },
  { label: 'NO_FACE', steps: [...capture, { ...failure('no_face','go'), values: { faceCount: 0 } }] },
  { label: 'NO_MATCH', steps: [...capture, detected, { ...failure('no_match','yunet'), values: { similarity: 0.23, threshold: 0.55 } }] },
  { label: 'LOW_QUALITY', steps: [...capture, failure('low_quality','go')] },
  { label: 'Duplicate attendance', steps: [...capture, ...validated, failure('duplicate','go')] },
  { label: 'Push success', steps: push },
  { label: 'Push failure', steps: [push[0], failure('push_failed','sqlite')] },
  { label: 'ESP32 disconnected', steps: [...device, { ...failure('device_offline','session'), metrics: { connectedDevices: 0, errors: 1 } }] },
  { label: 'Backend disconnected', steps: [{ stage: 'backend_ready' }, failure('backend_offline','api')] },
]
const baselineMetrics: Metrics = { activeSessions: 0, activeUsers: 3, connectedDevices: 0, attendanceRecorded: 8, errors: 0, registeredUsers: 26, authenticatedSessions: 5 }

export function demoSnapshot(): Snapshot {
  return { asOf: new Date().toISOString(), metrics: baselineMetrics, backendReadiness: 'ready', states: { go: 'backend_ready' } }
}

export const seededEvents: SystemEvent[] = ([...opening, ...device, ...capture, detected] as Step[]).map((step, index) => ({
  ...step, id: `demo-${index + 1}`, at: new Date(Date.now() - (7 - index) * 950).toISOString(),
  correlation: 'demo-run-01', session: session.ref,
  sessionState: step.sessionState && { ...step.sessionState, startedAt: new Date(Date.now() - 9000).toISOString() },
}))

export class DemoAdapter {
  event(scenario: number, cursor: number, startedAt: string): SystemEvent {
    const step = scenarios[scenario].steps[cursor]
    return { ...step, id: `demo-${cursor + 1}`, at: new Date().toISOString(), correlation: 'demo-run-01',
      session: session.ref, sessionState: step.sessionState && { ...step.sessionState, startedAt } }
  }
}
