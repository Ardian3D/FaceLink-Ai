import { useState } from 'react'
import { Activity, ArrowUpRight, ChevronsUpDown, Clock3, ListFilter, X } from 'lucide-react'
import { stages, type Component, type Connection, type Session, type SystemEvent } from '../lib/contracts'
import { topology } from '../lib/topology'
import type { Pick } from './Canvas'

const filters = [
  ['All events', []], ['User activity', ['users']], ['Email OTP', ['otp']], ['Academic sessions', ['session']],
  ['ESP32 & camera', ['device','camera']], ['Computer vision', ['yunet','sface']], ['Attendance', ['sqlite']],
  ['Push notifications', ['fcm']], ['Warnings and errors', []],
] as const
export const isProblem = (event:SystemEvent) => ['warning','error','offline'].includes(stages[event.stage][2])
const matches = (event:SystemEvent, filter:number) => {
  if (!filter) return true
  if (filter === 8) return isProblem(event)
  if (filter === 2) return event.stage.startsWith('otp_')
  return (filters[filter][1] as readonly string[]).includes(stages[event.stage][0])
}
const localZone = Intl.DateTimeFormat().resolvedOptions().timeZone
const clockOptions = { hour:'2-digit', minute:'2-digit', second:'2-digit' } as const
const localClock = new Intl.DateTimeFormat('en-GB', clockOptions)
const jakartaClock = new Intl.DateTimeFormat('en-GB', { ...clockOptions, timeZone:'Asia/Jakarta' })
const zoneDetails = new Intl.DateTimeFormat('en-GB', { timeZoneName:'short' })
const localZoneLabel = localZone === 'Asia/Jakarta' ? 'WIB' : zoneDetails.formatToParts().find(part => part.type === 'timeZoneName')?.value ?? 'Local time'
const toneLabels = { info:'Info', success:'Confirmed', warning:'Warning', error:'Error', offline:'Offline' }

function groupActivity(events:SystemEvent[]) {
  const groups = new Map<string, { correlation?:string; events:SystemEvent[] }>()
  for (const event of events) {
    const key = event.correlation ? `trace:${event.correlation}` : `event:${event.id}`
    const group = groups.get(key)
    if (group) group.events.push(event)
    else groups.set(key,{ correlation:event.correlation, events:[event] })
  }
  return groups
}
const fieldNames: Record<string,string> = {
  width:'JPEG width (px)', height:'JPEG height (px)', jpegBytes:'JPEG size (bytes)', uploadPercent:'Upload progress (%)',
  faceCount:'Face count', confidence:'Detection confidence', boxX:'Box left (normalized)', boxY:'Box top (normalized)',
  boxWidth:'Box width (normalized)', boxHeight:'Box height (normalized)', similarity:'Similarity score',
  threshold:'Recognition threshold', registeredStudents:'Registered students', sessionDurationSec:'Session duration (s)', lastSeenAgeSec:'Heartbeat age at observation (s)',
}

export function ActivityRail({ history, selected, onPick, onFocus, onHide, onCloseInspector, latestByNode, session, demo, connection }:{
  history:SystemEvent[]; selected?:Pick; onPick(pick:Pick):void; onFocus(node:Component):void; onHide():void; onCloseInspector():void;
  latestByNode:Partial<Record<Component,SystemEvent>>; session?:Session; demo:boolean; connection:Connection
}) {
  const [filter,setFilter] = useState(0)
  const [large,setLarge] = useState(false)
  const [wib,setWib] = useState(false)
  const stale = !demo && connection !== 'connected'
  const time = (value:string) => (wib ? jakartaClock : localClock).format(new Date(value))
  const zone = wib ? 'WIB' : localZoneLabel
  const events = history.filter(event => matches(event,filter))
  const event = selected?.event ?? (selected && !selected.edge ? latestByNode[selected.node] : undefined)
  const selectedTopology = selected && topology[selected.node]
  const isPreview = demo && selected?.node === 'camera'
  const icon = selectedTopology?.icon
  const EventIcon = icon ?? Activity

  return <aside className={`activity-rail ${large ? 'wide' : ''}`} aria-label="Activity and inspector">
    {selected && selectedTopology && <section className="inspector">
      <header className="rail-heading">
        <span className="inspector-label">Inspector</span>
        <button aria-label="Close inspector" title="Close inspector" onClick={onCloseInspector}><X size={16}/></button>
      </header>
      <div className="inspector-content">
        <div className="inspect-title"><span className="node-icon"><EventIcon size={20}/></span><div><h3>{selected.edge ? 'Connection' : selectedTopology.title}</h3><small>{demo ? 'Demo data' : stale ? 'Historical data' : 'Live data'}</small></div></div>
        <p>{selected.edge ? `${topology[selected.edge.source as Component].title} → ${selectedTopology.title}` : selectedTopology.detail}</p>
        {selected.edge && <p>Select an activity entry to see when this connection was used.</p>}
        {event && <><p className={`tone-${stages[event.stage][2]}`}>{stages[event.stage][1]}</p>
          <dl>
            <dt>Event</dt><dd>{event.stage}</dd><dt>Time ({zone})</dt><dd>{time(event.at)}</dd><dt>Severity</dt><dd>{toneLabels[stages[event.stage][2]]}</dd>
            {event.correlation && <><dt>Correlation</dt><dd>{event.correlation}</dd></>}
            {event.session && <><dt>Session</dt><dd>{event.session}</dd></>}
            {event.role && <><dt>Role</dt><dd>{event.role}</dd></>}
            {event.durationMs !== undefined && <><dt>Duration</dt><dd>{event.durationMs} ms</dd></>}
            {Object.entries(event.values ?? {}).map(([key,value]) => <div className="contents" key={key}><dt>{fieldNames[key]}</dt><dd>{value}</dd></div>)}
          </dl></>}
        {selected.node === 'session' && session && <dl>
          <dt>Session</dt><dd>{session.ref}</dd><dt>Started ({zone})</dt><dd>{time(session.startedAt)}</dd>
          <dt>State</dt><dd>{session.open ? 'Open' : 'Closed'}</dd>
          <dt>Registered</dt><dd>{session.registeredStudents ?? 'Unavailable'}</dd>
          <dt>Attendance</dt><dd>{session.attendanceCount ?? 'Unavailable'}</dd>
        </dl>}
        {isPreview && <details className="camera-preview"><summary>Camera preview · DEMO</summary>
          <figure>
            <div className="synthetic-frame" role="img" aria-label="Illustration of a synthetic test target inside a framing guide">
              <span className="preview-source">DEMO</span>
              <div className="target-guide"><div className="synthetic-target"><span/><span/><span/></div></div>
              <span className="preview-size">640 × 480</span>
            </div>
            <figcaption>Synthetic target · no camera frame</figcaption>
          </figure>
        </details>}
        <button className="outline-button" onClick={() => onFocus(selected.node)}><ArrowUpRight size={16}/> Focus on canvas</button>
      </div>
    </section>}
    <section className="timeline">
      <header className="rail-heading"><h2>Activity</h2>
        <div className="rail-actions"><button aria-label={large ? 'Shrink timeline' : 'Expand timeline'} title="Resize timeline" onClick={() => setLarge(!large)}><ChevronsUpDown size={16}/></button>
          <button aria-label="Hide timeline" title="Hide timeline" onClick={onHide}><X size={16}/></button></div></header>
      <div className="filter"><ListFilter size={15}/><select aria-label="Filter events" value={filter} onChange={e => setFilter(Number(e.target.value))}>
        {filters.map(([label],index) => <option value={index} key={label}>{label}</option>)}</select></div>
      <div className="event-list">
        {events.length === 0 && <div className="empty"><Activity size={18}/>
          <strong>{history.length ? 'No matching events' : 'No activity yet'}</strong>
          <span>{history.length ? 'Try a different filter.' : demo ? 'Play a scenario to see activity here.' : connection === 'connecting' ? 'Connecting to the live feed…' : 'Events appear here when the live feed is connected.'}</span>
        </div>}
        {Array.from(groupActivity(events), ([key,group]) => <div className="activity-group" key={key}>
          {group.correlation && group.events.length > 1 && <div className="trace-heading" aria-label={`Trace ${group.correlation}`}>
            <span>Trace</span><code title={group.correlation}>{group.correlation}</code><span>{group.events.length} events</span>
          </div>}
          {group.events.map(item => {
          const [component, label, tone] = stages[item.stage]
          const Icon = topology[component].icon
          return <button className={`event-row ${selected?.event?.id === item.id ? 'chosen' : ''}`} key={item.id}
            data-testid={`event-${item.stage}`} onClick={() => { onPick({node:component,event:item}); onFocus(component) }}>
            <span className={`event-dot tone-${tone}`}><Icon size={15}/></span>
            <span className="event-body"><strong>{label}</strong><small>{topology[component].title} · {toneLabels[tone]}{item.durationMs === undefined ? '' : ` · ${item.durationMs} ms`}</small></span>
            <time dateTime={item.at}>{time(item.at)}</time>
          </button>
          })}
        </div>)}
      </div>
      <footer className="rail-footer"><span>{events.length} event{events.length === 1 ? '' : 's'}{stale && events.length > 0 ? ' · Historical' : ''}</span>
        <label className="timezone"><Clock3 size={13}/><select aria-label="Activity time zone" value={wib ? 'wib' : 'local'} onChange={e => setWib(e.target.value === 'wib')}>
          <option value="local">Local time ({localZoneLabel})</option><option value="wib">WIB (Jakarta)</option>
        </select></label>
      </footer>
    </section>
  </aside>
}
