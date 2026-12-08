export const components = ['users','session','api','go','device','camera','yunet','sface','sqlite','otp','fcm'] as const
export type Component = typeof components[number]
export const severities = ['info','success','warning','error','offline'] as const
export type Severity = typeof severities[number]
export const links = [
  ['users','session'], ['session','device'], ['users','api'], ['device','camera'],
  ['device','go'], ['api','go'], ['go','yunet'], ['yunet','sface'],
  ['sface','go'], ['go','sqlite'], ['go','otp'], ['sqlite','fcm'], ['fcm','users'],
] as const satisfies readonly (readonly [Component, Component])[]
export const stages = {
  login: ['users','User signed in','success'],
  login_failed: ['users','Sign-in denied','warning'],
  logout: ['users','User signed out','info'],
  user_activity: ['users','Authenticated account activity','info'],
  class_created: ['session','Class created','success'],
  class_members_changed: ['session','Class membership updated','success'],
  class_lecturers_changed: ['session','Lecturer assignment updated','success'],
  session_created: ['session','Class session created','success'],
  device_standby: ['device','Terminal checked in · standby','info'],
  cv_failed: ['yunet','Vision processing failed','error'],
  manual_recorded: ['sqlite','Manual attendance saved','success'],
  push_dispatch: ['fcm','Push dispatch started','info'],
  push_display_requested: ['fcm','Device requested notification content','info'],
  backend_reachable: ['go','Backend reachable','info'],
  sqlite_ready: ['sqlite','SQLite ready','success'],
  cv_ready: ['yunet','Vision worker available','success'],
  session_open: ['session','Class session opened','success'],
  session_closed: ['session','Class session closed','info'],
  device_online: ['device','Terminal heartbeat received','success'],
  armed: ['device','Terminal armed for session','info'],
  capture: ['camera','JPEG captured','info'],
  upload: ['go','JPEG received over LAN','info'],
  request_validated: ['go','Session and request validated','info'],
  detected: ['yunet','One face detected','info'],
  matched: ['sface','Similarity met configured threshold','info'],
  identity_confirmed: ['go','Identity and attendance validated','info'],
  committed: ['sqlite','Attendance transaction committed','success'],
  push_queued: ['fcm','Notification queued','info'],
  push_accepted: ['fcm','FCM accepted dispatch','success'],
  push_received: ['users','Device receipt confirmed','success'],
  no_face: ['yunet','NO_FACE · attendance stopped','warning'],
  no_match: ['sface','NO_MATCH · attendance stopped','warning'],
  low_quality: ['yunet','LOW_QUALITY · attendance stopped','warning'],
  multiple_faces: ['yunet','Multiple faces · attendance stopped','warning'],
  ambiguous: ['sface','Ambiguous match · attendance stopped','warning'],
  duplicate: ['sqlite','Duplicate attendance rejected','warning'],
  session_mismatch: ['sqlite','Session mismatch · attendance stopped','warning'],
  database_failed: ['sqlite','Attendance transaction failed','error'],
  otp_requested: ['users','Email OTP requested','info'],
  otp_request_accepted: ['go','Backend accepted OTP request','info'],
  otp_request_rejected: ['go','Backend rejected OTP request','warning'],
  otp_dispatched: ['otp','OTP sent to provider','info'],
  otp_accepted: ['otp','Mail transport accepted the message','info'],
  otp_delivered: ['otp','Email delivery confirmed','success'],
  otp_bounced: ['otp','Email bounced','error'],
  otp_limited: ['go','OTP request rate limited','warning'],
  otp_failed: ['otp','Email dispatch failed','error'],
  push_failed: ['fcm','Push dispatch failed','error'],
  device_offline: ['device','Terminal disconnected','offline'],
  camera_failed: ['camera','Camera capture failed','error'],
  backend_offline: ['go','Backend disconnected','offline'],
  backend_ready: ['go','Backend readiness confirmed','success'],
  network_failed: ['api','Public API request failed','error'],
} as const satisfies Record<string, readonly [Component, string, Severity]>
export type Stage = keyof typeof stages
export const metrics = ['activeSessions','activeUsers','connectedDevices','attendanceRecorded','errors','registeredUsers','authenticatedSessions'] as const
export type Metrics = Partial<Record<typeof metrics[number], number>>
export const measurements = {
  width: [1, 8192], height: [1, 8192], jpegBytes: [1, 16000000], uploadPercent: [0, 100],
  faceCount: [0, 100], confidence: [0, 1], boxX: [0, 1], boxY: [0, 1],
  boxWidth: [0, 1], boxHeight: [0, 1], similarity: [-1, 1], threshold: [-1, 1],
  registeredStudents: [0, 100000], sessionDurationSec: [0, 864000],
  lastSeenAgeSec: [0, 864000],
} as const
export type Measurements = Partial<Record<keyof typeof measurements, number>>
export type Session = { ref: string; startedAt: string; expiresAt?: string; open: boolean; registeredStudents?: number; attendanceCount?: number }
export type Snapshot = {
  asOf: string; metrics: Metrics; session?: Session
  states: Partial<Record<Component, Stage>>
  lastEventId?: string; deviceExpiresAt?: number; backendReadiness?: 'ready' | 'offline'
}
export type SystemEvent = {
  id: string; at: string; stage: Stage; correlation?: string; session?: string
  from?: Component; durationMs?: number; metrics?: Metrics; values?: Measurements
  sessionState?: Session; role?: 'student' | 'lecturer' | 'admin'
}
export type Connection = 'unavailable' | 'connecting' | 'connected' | 'offline' | 'stale' | 'unauthorized' | 'error'
export type Observer = {
  status(value: Connection): void
  snapshot(value: Snapshot): void
  event(value: SystemEvent): void
}
export interface TelemetryAdapter {
  start(observer: Observer, signal: AbortSignal): Promise<void>
}

export const edgeId = (from: Component, to: Component) => `${from}--${to}`
