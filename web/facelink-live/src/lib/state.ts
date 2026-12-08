import { stages, type Component, type Connection, type Snapshot, type SystemEvent } from './contracts'
import { demoSnapshot, seededEvents } from './demo'

export type Feed = {
  connection: Connection
  snapshot?: Snapshot
  history: SystemEvent[]
  latest?: SystemEvent
  byNode: Partial<Record<Component, SystemEvent>>
}
export type Action =
  | { type:'reset'; demo:boolean; seed?:boolean }
  | { type:'connection'; connection:Connection }
  | { type:'snapshot'; snapshot:Snapshot }
  | { type:'event'; event:SystemEvent }

export function feedReducer(state: Feed, action: Action): Feed {
  switch (action.type) {
    case 'reset': {
      const initial: Feed = { connection: action.demo ? 'connected' : 'unavailable', snapshot: action.demo ? { ...demoSnapshot(), asOf: action.seed ? seededEvents[0].at : new Date().toISOString() } : undefined, history:[], byNode:{} }
      return action.seed ? seededEvents.reduce((feed, event) => feedReducer(feed, { type:'event', event }), initial) : initial
    }
    case 'connection':
      if (action.connection === 'unauthorized') return { connection:action.connection, history:[], byNode:{} }
      return { ...state, connection:action.connection, latest:action.connection === 'connected' ? state.latest : undefined }
    case 'snapshot':
      return { ...state, snapshot:action.snapshot, byNode:{}, latest:undefined }
    case 'event': {
      const { event } = action
      if (state.history.some(item => item.id === event.id)) return state
      const [node] = stages[event.stage]
      const history = [event, ...state.history].slice(0,200)
      if (!state.snapshot || Date.parse(event.at) < Date.parse(state.snapshot.asOf)) return { ...state, history }
      const metrics = {...state.snapshot.metrics, ...event.metrics}
      if (event.sessionState?.expiresAt) delete metrics.activeSessions
      if (event.metrics?.attendanceRecorded === undefined && ['committed','manual_recorded'].includes(event.stage)) delete metrics.attendanceRecorded
      return {
        ...state, history, latest:event, byNode:{ ...state.byNode, [node]:event },
        snapshot: {
          ...state.snapshot, asOf:event.at, states:{ ...state.snapshot.states, [node]:event.stage },
          backendReadiness: event.stage === 'backend_ready' ? 'ready' : event.stage === 'backend_offline' ? 'offline' : state.snapshot.backendReadiness,
          deviceExpiresAt: event.values?.lastSeenAgeSec !== undefined ? Date.parse(event.at) + (45 - event.values.lastSeenAgeSec) * 1000
            : event.stage === 'device_offline' ? undefined : state.snapshot.deviceExpiresAt,
          metrics, session:event.sessionState ?? state.snapshot.session,
        },
      }
    }
  }
}

export const initialFeed = (): Feed => feedReducer({ connection:'unavailable', history:[], byNode:{} }, { type:'reset', demo:true, seed:true })
