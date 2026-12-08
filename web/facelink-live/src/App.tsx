import { useEffect, useReducer, useRef, useState } from 'react'
import { Activity, AudioLines, ChevronDown, CircleUserRound, Clock3, Database, GitFork, History, LoaderCircle, Maximize, Minimize, Monitor, Pause, Play, Radio, RotateCcw, TriangleAlert, Users } from 'lucide-react'
import { Canvas, type Jump, type Pick } from './components/Canvas'
import { ActivityRail, isProblem } from './components/Activity'
import { OperatorLogin } from './components/OperatorLogin'
import { DemoAdapter, scenarios } from './lib/demo'
import { LiveAdapter } from './lib/live'
import { stages, type Component, type Connection } from './lib/contracts'
import { feedReducer, initialFeed } from './lib/state'

const demoAdapter = new DemoAdapter()
const liveEnabled = import.meta.env.VITE_LIVE_TELEMETRY_ENABLED === 'true'
const liveAdapter = new LiveAdapter(import.meta.env.VITE_API_BASE_URL || 'https://api.facelink.online', liveEnabled)
const connectionLabels: Record<Connection,string> = {
  unavailable:'Telemetry unavailable', connecting:'Connecting', connected:'Connected', offline:'Disconnected',
  stale:'Updates paused', unauthorized:'Operator access required', error:'Telemetry error',
}

const connectionDetails: Partial<Record<Connection,string>> = {
  unavailable:'This system has no live telemetry feed yet.',
  connecting:'Waiting for the next update.',
  offline:'Reconnecting automatically.',
  stale:'The feed stopped responding. Reconnecting automatically.',
  unauthorized:'An authorized account is needed to see live activity.',
  error:'Could not load live activity. Retrying automatically.',
}

export function App() {
  const [demo,setDemo] = useState(true)
  const [feed,dispatch] = useReducer(feedReducer, undefined, initialFeed)
  const [scenario,setScenario] = useState(0)
  const [cursor,setCursor] = useState(7)
  const [speed,setSpeed] = useState(1)
  const [playing,setPlaying] = useState(false)
  const [presentation,setPresentation] = useState(false)
  const [fullscreen,setFullscreen] = useState(false)
  const [notice,setNotice] = useState('')
  const [rail,setRail] = useState(true)
  const [follow,setFollow] = useState(false)
  const [selected,setSelected] = useState<Pick>()
  const [jump,setJump] = useState<Jump>()
  const [retry,setRetry] = useState(0)
  const [login,setLogin] = useState(false)
  const [signingOut,setSigningOut] = useState(false)
  const [pulse,setPulse] = useState(true)
  const [deviceFresh,setDeviceFresh] = useState(false)
  const accountMenu = useRef<HTMLDetailsElement>(null)
  const startedAt = useRef(new Date(Date.now() - 9000).toISOString())
  const snapshot = feed.snapshot
  const fresh = feed.connection === 'connected'
  const backendOffline = fresh && snapshot?.backendReadiness === 'offline'
  const active = fresh && (pulse || feed.latest && isProblem(feed.latest)) ? feed.latest : undefined
  const [sessionClock,setSessionClock] = useState(Date.now)
  const session = fresh ? snapshot?.session : undefined
  const sessionOpen = Boolean(session?.open && (!session.expiresAt || Date.parse(session.expiresAt) > sessionClock))

  useEffect(() => {
    if (!session?.expiresAt) return
    setSessionClock(Date.now())
    const delay = Date.parse(session.expiresAt) - Date.now()
    if (delay <= 0) return
    const timer = setTimeout(() => setSessionClock(Date.now()), Math.min(delay+20, 2_147_483_647))
    return () => clearTimeout(timer)
  },[session?.expiresAt])

  useEffect(() => {
    if (demo) return
    const controller = new AbortController()
    void liveAdapter.start({
      status:connection => dispatch({type:'connection',connection}),
      snapshot:value => dispatch({type:'snapshot',snapshot:value}),
      event:event => dispatch({type:'event',event}),
    },controller.signal)
    return () => controller.abort()
  }, [demo,retry])
  useEffect(() => {
    if (!demo || !playing) return
    const run = scenarios[scenario].steps
    if (cursor >= run.length) return
    const timer = setTimeout(() => {
      dispatch({type:'event',event:demoAdapter.event(scenario,cursor,startedAt.current)})
      setCursor(cursor + 1)
      if (cursor + 1 === run.length) setPlaying(false)
    },700 / speed)
    return () => clearTimeout(timer)
  },[demo,playing,scenario,cursor,speed])
  useEffect(() => {
    setPulse(true)
    const timer = setTimeout(() => setPulse(false),1250)
    return () => clearTimeout(timer)
  },[feed.latest])
  useEffect(() => {
    if (demo || !fresh) { setDeviceFresh(demo); return }
    const age = (snapshot?.deviceExpiresAt ?? 0) - Date.now()
    setDeviceFresh(age > 0)
    const timer = setTimeout(() => setDeviceFresh(false),Math.max(0,age))
    return () => clearTimeout(timer)
  },[demo,fresh,snapshot?.deviceExpiresAt])
  useEffect(() => {
    const change = () => setFullscreen(Boolean(document.fullscreenElement))
    document.addEventListener('fullscreenchange',change)
    return () => document.removeEventListener('fullscreenchange',change)
  },[])
  useEffect(() => {
    if (feed.connection === 'unauthorized') setSelected(undefined)
  },[feed.connection])

  function clearView() { setSelected(undefined); setJump(undefined); setNotice('') }
  function reset(index = scenario) {
    setPlaying(false); setScenario(index); setCursor(0); startedAt.current = new Date().toISOString()
    dispatch({type:'reset',demo:true}); clearView()
  }
  function changeMode(value:boolean) {
    accountMenu.current?.removeAttribute('open')
    if (demo === value) return
    setDemo(value); setPlaying(false); setCursor(value ? 7 : 0); setScenario(0)
    dispatch({type:'reset',demo:value,seed:value}); clearView()
  }
  async function signOut() {
    accountMenu.current?.removeAttribute('open')
    setSigningOut(true)
    try {
      await liveAdapter.logout()
      dispatch({type:'reset',demo:false})
      clearView()
      setRetry(value => value + 1)
    } catch {
      setNotice('Could not sign out. Check the connection and try again.')
    } finally { setSigningOut(false) }
  }
  function play() {
    if (playing) { setPlaying(false); return }
    if (cursor >= scenarios[scenario].steps.length) reset()
    setPlaying(true)
  }
  function select(pick?:Pick) {
    setSelected(pick)
    if (pick && !presentation) setRail(true)
  }
  function focus(node:Component) { setJump({ node,key:performance.now() }) }
  async function toggleFullscreen() {
    try {
      if (document.fullscreenElement) await document.exitFullscreen()
      else await document.documentElement.requestFullscreen()
    } catch { setNotice('Fullscreen is unavailable in this browser context.') }
  }

  const states = fresh && snapshot ? {...snapshot.states} : undefined
  const currentMetrics = fresh && snapshot ? {...snapshot.metrics} : undefined
  if (states && !deviceFresh && states.device !== 'device_offline') {
    delete states.device
    if (currentMetrics) delete currentMetrics.connectedDevices
  }
  const metrics = [
    [Clock3,'Active sessions',currentMetrics?.activeSessions], [Users,'Active users',currentMetrics?.activeUsers],
    [Radio,'Connected devices',currentMetrics?.connectedDevices], [Database,'Attendance recorded',currentMetrics?.attendanceRecorded],
    [TriangleAlert,'Errors',currentMetrics?.errors],
    [Activity,'Backend',backendOffline ? 'Offline' : fresh && snapshot?.backendReadiness === 'ready' ? 'Ready' : states?.go === 'backend_reachable' ? 'Reachable' : 'Unknown'],
  ] as const
  return <div className={`app ${presentation ? 'presentation' : ''}`}>
    <header className="topbar">
      <a className="brand" href="./" aria-label="FaceLink Live home"><img src="/facelink-mark.png" alt=""/><span>FaceLink <b>Live</b></span></a>
      <div className="top-middle">
        <span className={`connection ${demo && !backendOffline ? 'demo' : fresh && !backendOffline ? 'online' : ''}`}><i/>{demo ? backendOffline ? 'Simulated disconnect' : 'Simulation' : connectionLabels[feed.connection]}</span>
        <span className="environment">{demo ? 'Sandbox' : 'Live'}</span>
        {sessionOpen && <span className="active-session"><span/>Session active</span>}
      </div>
      <div className="top-actions">
        <button className="outline-button" aria-label={presentation ? 'Exit presentation' : 'Presentation'} aria-pressed={presentation} onClick={() => {setPresentation(!presentation);setNotice('')}}><Monitor size={16}/><span>{presentation ? 'Exit presentation' : 'Presentation'}</span></button>
        <button className="square" aria-label={fullscreen ? 'Exit fullscreen' : 'Fullscreen'} title={fullscreen ? 'Exit fullscreen' : 'Fullscreen'} onClick={() => void toggleFullscreen()}>{fullscreen ? <Minimize size={17}/> : <Maximize size={17}/>}</button>
        {!presentation && <details ref={accountMenu} className="operator"><summary title="Account" aria-label="Account"><CircleUserRound size={19}/><ChevronDown size={12}/></summary>
          <div><b>Account</b><small>{demo ? 'Demo access' : 'Backend session required'}</small>
            <button onClick={() => changeMode(!demo)}>Switch to {demo ? 'Live' : 'Demo'}</button>
            {!demo && liveEnabled && <><button onClick={() => {accountMenu.current?.removeAttribute('open');setLogin(true)}}>Sign in</button><button disabled={signingOut} onClick={() => void signOut()}>Sign out</button></>}
          </div></details>}
      </div>
    </header>
    <main>
      <section className="workspace-head">
        <h1>System Overview</h1>
        <div className="mode-switch" aria-label="Telemetry mode"><button aria-pressed={demo} onClick={() => changeMode(true)}><AudioLines size={15}/> Demo</button>
          <button aria-pressed={!demo} onClick={() => changeMode(false)}><Radio size={15}/> Live</button></div>
      </section>
      {!presentation && <div className="metrics" aria-label="System summary">
        {metrics.map(([Icon,label,value]) => <div className="metric" key={label}><Icon size={15}/><span>{label}</span><strong>{value ?? '—'}</strong></div>)}
      </div>}
      <div className="workspace">
        <section className="flow-panel" aria-label="System topology">
          <header className="canvas-header"><div><GitFork size={17}/><h2>System Flow</h2><span className="component-count">11 components</span></div>
            <div>{!rail && !presentation && <button className="outline-button" onClick={() => setRail(true)}><History size={15}/> Activity</button>}<span className={`source-tag ${demo ? 'is-demo' : ''}`}>{demo ? 'DEMO DATA' : 'Live'}</span></div></header>
          {(!demo && !fresh || backendOffline) && <div className="banner" data-state={feed.connection} role="status">
            {!demo && feed.connection === 'connecting' ? <LoaderCircle className="connection-spinner" size={15}/> : <TriangleAlert size={15}/>}
            <div><strong>{backendOffline ? demo ? 'Simulated backend disconnect' : 'Backend offline' : connectionLabels[feed.connection]}</strong>
              {!demo && connectionDetails[feed.connection] && <small>{connectionDetails[feed.connection]}</small>}</div>
            {liveEnabled && !presentation && feed.connection === 'unauthorized' && <button className="outline-button" onClick={() => setLogin(true)}>Sign in</button>}
          </div>}
          {notice && <div className="banner notice" role="status">{notice}<button aria-label="Dismiss notice" onClick={() => setNotice('')}>×</button></div>}
          <Canvas states={states} metrics={currentMetrics} active={active} selected={presentation ? undefined : selected} jump={jump}
            presentation={presentation} follow={follow} onFollow={() => setFollow(!follow)} onPick={select} onActive={() => {
              const node = selected?.node ?? (feed.latest && stages[feed.latest.stage][0])
              if (node) focus(node); else setNotice('Select a node or play a scenario to focus it.')
            }} onError={() => {
              const event = feed.history.find(isProblem)
              if (!event) { setNotice('No errors in the current activity.'); return }
              const node = stages[event.stage][0]; select({ node,event }); focus(node)
            }}/>
          <div className="canvas-footer"><span><i className="legend-active"/> Processing</span><span><i className="legend-success"/> Confirmed</span><span><i className="legend-warning"/> Warning</span><span><i className="legend-offline"/> Unknown / offline</span></div>
        </section>
        {rail && !presentation && <ActivityRail history={feed.history} selected={selected} onPick={select} onFocus={focus} onHide={() => setRail(false)}
          onCloseInspector={() => setSelected(undefined)} latestByNode={feed.byNode} session={session ? {...session,open:sessionOpen} : undefined} connection={feed.connection} demo={demo}/>}
      </div>
      {demo && <section className="playback" aria-label="Demo controls">
        <div className="play-caption"><AudioLines size={18}/><div><strong>Demo playback</strong><small>Synthetic events</small></div></div>
        <button className="play-button" onClick={play}>{playing ? <Pause size={16}/> : <Play size={16}/>} {playing ? 'Pause' : 'Play'}</button>
        <button className="square" aria-label="Reset simulation" title="Reset simulation" onClick={() => reset()}><RotateCcw size={17}/></button>
        <label className="scenario"><span>Scenario</span><select aria-label="Scenario" value={scenario} onChange={e => reset(Number(e.target.value))}>
          {scenarios.map(({label},index) => <option value={index} key={label}>{label}</option>)}</select></label>
        <label className="speed"><span className="sr-only">Playback speed</span><select value={speed} onChange={e => setSpeed(Number(e.target.value))}>
          {[.5,1,2,4].map(rate => <option value={rate} key={rate}>{rate}×</option>)}</select></label>
        <div className="progress"><progress aria-label="Scenario progress" value={cursor} max={scenarios[scenario].steps.length}/><small>{cursor} / {scenarios[scenario].steps.length}</small></div>
      </section>}
    </main>
    {login && !demo && <OperatorLogin adapter={liveAdapter} onClose={() => setLogin(false)} onSuccess={() => {
      setLogin(false)
      clearView()
      dispatch({type:'reset',demo:false})
      setRetry(value => value + 1)
    }}/>}
  </div>
}
