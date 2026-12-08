import { memo, useEffect, useState } from 'react'
import { Background, BackgroundVariant, BaseEdge, getSmoothStepPath, Handle, MarkerType, MiniMap, Position, ReactFlow, useNodesState, useReactFlow, useStore,
  type Edge, type EdgeProps, type Node, type NodeProps } from '@xyflow/react'
import { AlertTriangle, Crosshair, Focus, Map, Minus, Plus, RotateCcw, Route } from 'lucide-react'
import { components, edgeId, links, stages, type Component, type Metrics, type Stage, type SystemEvent } from '../lib/contracts'
import { topology } from '../lib/topology'

export type Pick = { node: Component; event?: SystemEvent; edge?: Edge }
export type Jump = { node: Component; key: number }
type CardData = {
  component:Component; stage?:Stage; signal?:string; selected?:boolean; expanded?:boolean
  present?:boolean; summary?:string; onToggle(id:Component):void
}
type GraphNode = Node<CardData, 'component'> | Node<{ label:string }, 'heading'>

const fitOptions = { padding:.13, maxZoom:1 }
const shortStatus = { info:'In progress', success:'Confirmed', warning:'Warning', error:'Error', offline:'Offline', idle:'Unknown' }
const handles = [Position.Top, Position.Right, Position.Bottom, Position.Left]
const ComponentCard = memo(function ComponentCard({ data }: NodeProps<Node<CardData,'component'>>) {
  const detail = useStore(state => state.transform[2] >= 1.08 ? 2 : state.transform[2] >= .59 ? 1 : 0)
  const { component, stage, selected, expanded, present, summary } = data
  const item = topology[component]
  const status = stage ? stages[stage][2] : 'idle'
  const statusText = stage ? stages[stage][1] : 'No status yet'
  const Icon = item.icon
  return <article data-testid={`node-${component}`} data-status={status} data-signal={data.signal} className={`graph-card ${selected ? 'picked' : ''} ${component === 'go' ? 'core-node' : ''}`}>
    {handles.flatMap(position => [
      <Handle key={`in-${position}`} id={`in-${position}`} position={position} style={component === 'go' && position === Position.Right ? { top:'73%' } : undefined} type="target" isConnectable={false}/>,
      <Handle key={`out-${position}`} id={`out-${position}`} position={position} style={component === 'go' && position === Position.Right ? { top:'38%' } : undefined} type="source" isConnectable={false}/>,
    ])}
    <div className="node-title"><span className={`node-icon ${item.group.toLowerCase()}`}><Icon size={19}/></span>
      <div><strong>{item.title}</strong>{detail > 0 && <small>{item.sub}</small>}</div>
      {!present && <button className="node-expand nodrag nopan" aria-expanded={Boolean(expanded)} aria-label={`${expanded ? 'Collapse' : 'Expand'} ${item.title}`} onClick={e => { e.stopPropagation(); data.onToggle(component) }}>{expanded ? <Minus size={14}/> : <Plus size={14}/>}</button>}
    </div>
    <div className={`node-state tone-${status}`}><i/>{detail === 0 ? shortStatus[status] : statusText}</div>
    {!present && (expanded || detail === 2) && <div className="node-extra">{summary ?? item.detail}</div>}
    {!present && expanded && summary && <div className="node-extra">{item.detail}</div>}
  </article>
})
function ColumnHeading({ data }: NodeProps<Node<{ label:string },'heading'>>) {
  return <div className="column-label"><span/>{data.label}</div>
}
const nodeTypes = { component:ComponentCard, heading:ColumnHeading }
type FlowEdge = Edge<{ pulse?: string; local?: boolean }, 'flow'>

function FlowConnection({ id, data, style, markerEnd, sourceX, sourceY, sourcePosition, targetX, targetY, targetPosition }:EdgeProps<FlowEdge>) {
  const [path, labelX, labelY] = getSmoothStepPath({
    sourceX, sourceY, sourcePosition, targetX, targetY, targetPosition, borderRadius:12, offset:id.startsWith('fcm--') ? 28 : 20,
    centerX:id === 'go--otp' && targetX > sourceX ? sourceX + 45 : undefined,
  })
  return <>
    <BaseEdge id={id} path={path} markerEnd={markerEnd} style={style}
      label={data?.local ? 'LAN' : undefined} labelX={labelX} labelY={labelY}
      labelStyle={{fill:'#b0b1bd',fontSize:11}} labelBgStyle={{fill:'#17171c'}} labelBgPadding={[5,3]}/>
    {data?.pulse && <circle key={data.pulse} r="3.4" fill={style?.stroke} className="flow-particle" aria-hidden="true">
      <animateMotion path={path} dur="620ms" repeatCount="1" fill="freeze"/>
      <animate attributeName="opacity" values="0;1;1;0" keyTimes="0;0.14;0.78;1" dur="620ms" fill="freeze"/>
    </circle>}
  </>
}
const edgeTypes = { flow:FlowConnection }
const layout: GraphNode[] = [
  ...(['Client & edge','Core services','Computer vision','Delivery'] as const).map((label,index): GraphNode => ({
    id:`heading-${index}`, type:'heading', data:{label}, position:{ x:index * 290, y:-18 },
    draggable:false, selectable:false, focusable:false,
  })),
  ...components.map((component): GraphNode => ({ id:component, type:'component',
    position:{ x:topology[component].x, y:topology[component].y }, data:{ component, onToggle:() => {} },
  })),
]

function port(from: Component, to: Component) {
  const a = topology[from], b = topology[to]
  if (from === 'sface' && to === 'go') return [Position.Left, Position.Right]
  if (from === 'fcm') return [Position.Bottom, Position.Left]
  if (a.x === b.x) return a.y < b.y ? [Position.Bottom, Position.Top] : [Position.Top, Position.Bottom]
  return a.x < b.x ? [Position.Right, Position.Left] : [Position.Left, Position.Right]
}
function summaryFor(component:Component, metrics?:Metrics) {
  if (!metrics) return
  const summaries: Partial<Record<Component, string>> = {
    users: `${metrics.registeredUsers ?? '—'} registered · ${metrics.authenticatedSessions ?? '—'} sessions · ${metrics.activeUsers ?? '—'} active`,
    device: `${metrics.connectedDevices ?? '—'} connected terminal(s)`,
    sqlite: `${metrics.attendanceRecorded ?? '—'} attendance records`,
    session: `${metrics.activeSessions ?? '—'} active session(s)`,
  }
  return summaries[component]
}

export function Canvas({ states, metrics, active, selected, jump, presentation, follow, onFollow, onPick, onActive, onError }:{
  states?:Partial<Record<Component,Stage>>; metrics?:Metrics; active?:SystemEvent; selected?:Pick; jump?:Jump;
  presentation:boolean; follow:boolean; onFollow():void; onPick(pick?:Pick):void; onActive():void; onError():void
}) {
  const [nodes, setNodes, changeNodes] = useNodesState<GraphNode>(layout)
  const [map, setMap] = useState(true)
  const [expanded, setExpanded] = useState<Partial<Record<Component,boolean>>>({})
  const graph = useReactFlow()
  const zoom = useStore(state => state.transform[2])
  const [reduced,setReduced] = useState(() => window.matchMedia('(prefers-reduced-motion: reduce)').matches)
  useEffect(() => {
    const preference = window.matchMedia('(prefers-reduced-motion: reduce)')
    const change = () => setReduced(preference.matches)
    preference.addEventListener('change',change)
    return () => preference.removeEventListener('change',change)
  },[])
  useEffect(() => {
    let resizeFrame = 0
    const frame = requestAnimationFrame(() => {
      resizeFrame = requestAnimationFrame(() => { void graph.fitView(fitOptions) })
    })
    return () => { cancelAnimationFrame(frame); cancelAnimationFrame(resizeFrame) }
  },[presentation,graph])
  const duration = reduced ? 0 : 320
  const highlighted = selected?.event ?? active
  const to = highlighted && stages[highlighted.stage][0]
  const from = highlighted?.from
  const activeSeverity = highlighted && stages[highlighted.stage][2]

  useEffect(() => {
    if (!jump) return
    const node = graph.getNode(jump.node)
    if (node) void graph.setCenter(node.position.x + 112, node.position.y + 50, { zoom:Math.max(graph.getZoom(),.9), duration })
  }, [jump, graph, duration])
  useEffect(() => {
    if (!follow || !active) return
    const node = graph.getNode(stages[active.stage][0])
    if (node) void graph.setCenter(node.position.x + 112, node.position.y + 50, { zoom:Math.max(graph.getZoom(),.85), duration })
  }, [active, follow, graph, duration])

  const edges = links.map(([source,target]): FlowEdge => {
    const id = edgeId(source,target)
    const isHighlight = (from === source && to === target) || selected?.edge?.id === id
    const [output,input] = port(source,target)
    const severity = isHighlight ? activeSeverity : undefined
    const color = isHighlight ? severity === 'success' ? '#4ade80' : severity === 'warning' ? '#ffb020' : severity === 'error' || severity === 'offline' ? '#ff5a5f' : '#ff4149' : '#565660'
    const pulse = !reduced && active?.from === source && stages[active.stage][0] === target
      && (stages[active.stage][2] === 'info' || stages[active.stage][2] === 'success') && !selected ? active.id : undefined
    return { id, source,target, sourceHandle:`out-${output}`, targetHandle:`in-${input}`, type:'flow',
      data:{ pulse, local:source === 'device' && target === 'go' },
      ariaLabel:source === 'device' && target === 'go' ? 'ESP32-S3 to Go Backend over LAN' : `${topology[source].title} to ${topology[target].title}`,
      className:isHighlight ? 'signal' : '',
      markerEnd:{ type:MarkerType.ArrowClosed, color, width:13, height:13 },
      style:{ stroke:color,strokeWidth:isHighlight ? 1.95 : 1.3 }, zIndex:isHighlight ? 1 : 0,
    }
  })
  const visibleNodes = nodes.map((node):GraphNode => {
    if (node.type !== 'component') return node
    const component = node.data.component
    return { ...node, selected:selected?.node === component && !selected.edge, data:{ component, stage:states?.[component],
      selected:selected?.node === component && !selected.edge, signal:component === to ? activeSeverity : undefined,
      expanded:expanded[component], summary:summaryFor(component,metrics), present:presentation,
      onToggle:id => setExpanded(previous => ({...previous,[id]:!previous[id]})),
    }}
  })
  const fit = () => { void graph.fitView({ ...fitOptions, duration }) }
  return <div className="canvas">
    <ReactFlow nodes={visibleNodes} edges={edges} nodeTypes={nodeTypes} edgeTypes={edgeTypes} onNodesChange={changeNodes}
      onNodeClick={(_,node) => { if (node.type === 'component') onPick({ node:node.data.component }) }}
      onEdgeClick={(_,edge) => onPick({ node:edge.target as Component, edge })}
      onPaneClick={() => onPick()} nodesConnectable={false} fitView fitViewOptions={fitOptions}
      minZoom={.19} maxZoom={2} deleteKeyCode={null}>
      <Background variant={BackgroundVariant.Dots} gap={19} size={1.1} color="#3a3a43"/>
      {map && <MiniMap pannable zoomable nodeStrokeWidth={1.5} ariaLabel="Canvas minimap" nodeColor={node => node.id === to ? '#ff4149' : '#43434b'}/>}
    </ReactFlow>
    <div className="canvas-tools">
      <div className="toolgroup">
        <button title="Zoom in" aria-label="Zoom in" onClick={() => void graph.zoomIn({duration})}><Plus size={17}/></button>
        <output aria-label="Zoom level">{Math.round(zoom * 100)}%</output>
        <button title="Zoom out" aria-label="Zoom out" onClick={() => void graph.zoomOut({duration})}><Minus size={17}/></button>
        <button title="Fit view" aria-label="Fit view" onClick={fit}><Focus size={17}/></button>
        <button title="Reset layout" aria-label="Reset layout" onClick={() => {setNodes(layout);setExpanded({}); requestAnimationFrame(fit)}}><RotateCcw size={16}/></button>
      </div>
      <div className="toolgroup">
        <button title="Toggle minimap" aria-label="Toggle minimap" aria-pressed={map} onClick={() => setMap(!map)}><Map size={16}/></button>
        <button title="Focus selected or active node" aria-label="Focus active node" onClick={onActive}><Crosshair size={16}/></button>
        <button title="Focus latest error" aria-label="Focus error" onClick={onError}><AlertTriangle size={16}/></button>
        <button title="Follow active event" aria-label="Follow active event" aria-pressed={follow} onClick={onFollow}><Route size={16}/></button>
      </div>
    </div>
  </div>
}
