// Thin typed wrappers around the Go methods that Wails binds to window.go.
import type {
  ClusterInfo,
  ContextList,
  LogEvent,
  LogRequest,
  LogSource,
  NamespaceObjects,
  ProbeResult,
  SearchItem,
  Settings,
  SubEvent,
  SubResult,
  Summary,
  TableRequest,
  TableResult,
} from './types'

declare global {
  interface Window {
    go: any
    runtime: any
  }
}

function app(): any {
  const g = window.go?.main?.App
  if (!g) throw new Error('The Go backend is not available. Start the app with wails dev or open the built app.')
  return g
}

function on(event: string, cb: (data: any) => void): () => void {
  if (!window.runtime?.EventsOn) return () => {}
  return window.runtime.EventsOn(event, cb)
}

export const api = {
  listContexts: (): Promise<ContextList> => app().ListContexts(),
  probeContexts: (names: string[]): Promise<void> => app().ProbeContexts(names),
  connect: (name: string, refresh = false): Promise<ClusterInfo> => app().Connect(name, refresh),
  disconnect: (name: string): Promise<void> => app().Disconnect(name),
  listTable: (req: TableRequest): Promise<TableResult> => app().ListTable(norm(req)),
  subscribe: (req: TableRequest): Promise<SubResult> => app().Subscribe(norm(req)),
  unsubscribe: (id: string): Promise<void> => app().Unsubscribe(id),
  getYAML: (ctx: string, key: string, ns: string, name: string, reveal: boolean): Promise<string> =>
    app().GetYAML(ctx, key, ns, name, reveal),
  startLogs: (req: LogRequest): Promise<string> => app().StartLogs(req),
  addLogs: (id: string, sources: LogSource[]): Promise<void> => app().AddLogs(id, sources),
  stopLogs: (id: string): Promise<void> => app().StopLogs(id),
  saveText: (name: string, content: string): Promise<string> => app().SaveText(name, content),
  summary: (ctx: string): Promise<Summary> => app().ResourceSummary(ctx),
  namespaceObjects: (ctx: string, ns: string): Promise<NamespaceObjects> => app().NamespaceObjects(ctx, ns),
  searchIndex: (ctx: string): Promise<SearchItem[]> => app().SearchIndex(ctx),
  getSettings: (): Promise<Settings> => app().GetSettings(),
  saveSettings: (s: Settings): Promise<void> => app().SaveSettings(s),
  stopAll: (ctx: string): Promise<void> => app().StopAll(ctx),
  activeStreams: (): Promise<number> => app().ActiveStreams(),
}

function norm(r: TableRequest): Required<TableRequest> {
  return {
    context: r.context,
    key: r.key,
    namespace: r.namespace ?? '',
    labelSelector: r.labelSelector ?? '',
    fieldSelector: r.fieldSelector ?? '',
    includeObject: !!r.includeObject,
    yaml: !!r.yaml,
    reveal: !!r.reveal,
  }
}

// One listener per event name. Handlers are routed by id, so that many
// views can stream at once without many runtime listeners.
const subHandlers = new Map<string, (e: SubEvent) => void>()
const logHandlers = new Map<string, (e: LogEvent) => void>()
const probeHandlers = new Set<(p: ProbeResult) => void>()
// Events can arrive before the caller registers its handler (the Go side
// starts to stream before the call returns). Keep them until then.
const early = new Map<string, any[]>()
let wired = false

function deliver(map: Map<string, (e: any) => void>, e: { id: string }) {
  const h = map.get(e.id)
  if (h) return h(e)
  const list = early.get(e.id) ?? []
  if (list.length < 500) list.push(e)
  early.set(e.id, list)
}

export function wireEvents() {
  if (wired) return
  wired = true
  on('sub', (e: SubEvent) => deliver(subHandlers, e))
  on('logs', (e: LogEvent) => deliver(logHandlers, e))
  on('probe', (p: ProbeResult) => probeHandlers.forEach((h) => h(p)))
}

function register<T>(map: Map<string, (e: T) => void>, id: string, h: (e: T) => void) {
  map.set(id, h)
  const pending = early.get(id)
  if (pending) {
    early.delete(id)
    pending.forEach((e) => h(e))
  }
  return () => {
    map.delete(id)
    early.delete(id)
  }
}

export const events = {
  onSub(id: string, h: (e: SubEvent) => void) {
    return register(subHandlers, id, h)
  },
  onLogs(id: string, h: (e: LogEvent) => void) {
    return register(logHandlers, id, h)
  },
  drop(id: string) {
    early.delete(id)
  },
  onProbe(h: (p: ProbeResult) => void) {
    probeHandlers.add(h)
    return () => probeHandlers.delete(h)
  },
}

export function copyText(text: string) {
  if (window.runtime?.ClipboardSetText) return window.runtime.ClipboardSetText(text)
  return navigator.clipboard?.writeText(text)
}

export function errText(e: unknown): string {
  if (!e) return ''
  if (typeof e === 'string') return e
  if (e instanceof Error) return e.message
  return String(e)
}
