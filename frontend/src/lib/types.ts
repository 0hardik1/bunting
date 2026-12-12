export interface ContextInfo {
  name: string
  cluster: string
  user: string
  namespace: string
  server: string
  current: boolean
  auth: string
  provider: string
  source: string
}

export interface ContextList {
  contexts: ContextInfo[]
  files: string[]
  error: string
}

export interface ProbeResult {
  context: string
  reachable: boolean
  version: string
  latencyMs: number
  error: string
}

export interface Kind {
  key: string
  group: string
  version: string
  resource: string
  kind: string
  label: string
  namespaced: boolean
  section: string
  custom: boolean
  shortNames: string[]
  order: number
}

export interface ClusterInfo {
  context: string
  version: string
  kinds: Kind[]
  defaultNamespace: string
  discoveryWarning: string
}

export interface Column {
  name: string
  type: string
  format: string
  description: string
  priority: number
}

export interface OwnerRef {
  apiVersion: string
  kind: string
  name: string
  uid: string
  controller: boolean
}

// One entry of metadata.managedFields: a client that set fields of the
// object. time is the last write of this manager to the object.
export interface FieldManager {
  manager: string
  operation: string
  subresource?: string
  time?: string
}

// The managers of the labels and annotations of an object. The numbers are
// indexes of managers. A key can have more than one manager, or none.
export interface Managed {
  managers: FieldManager[]
  labels?: Record<string, number[]>
  annotations?: Record<string, number[]>
}

export interface Row {
  uid: string
  name: string
  namespace: string
  created: string
  deleting: boolean
  cells: unknown[]
  labels: Record<string, string> | null
  owners: OwnerRef[] | null
  // The full object. In a list of events it has only the fields that the
  // UI shows (see eventView in tables.go).
  object?: any
  yaml?: string
  // Comes with yaml, on the page of one object.
  managed?: Managed
  // The place of the row in its table: a row with a lower number comes
  // first. LiveTable sets it. It does not come from the backend.
  ord?: number
}

export interface TableResult {
  context: string
  key: string
  namespace: string
  columns: Column[]
  rows: Row[]
  // The cluster has more objects than the list can show (20,000).
  truncated?: boolean
}

export interface TableRequest {
  context: string
  key: string
  namespace?: string
  labelSelector?: string
  fieldSelector?: string
  includeObject?: boolean
  yaml?: boolean
  reveal?: boolean
}

export interface SubEvent {
  id: string
  reset?: TableResult
  upserts?: Row[]
  deletes?: string[]
  status?: string
  error?: string
  // All pages of the list have arrived.
  complete?: boolean
  // Comes with complete: the list stopped at 20,000 objects and the
  // cluster has more.
  truncated?: boolean
}

export interface SubResult {
  id: string
  table: TableResult
  // The table has only the first page. The other pages arrive as events.
  partial?: boolean
}

// One container of one pod, in a log stream of many pods.
export interface LogSource {
  pod: string
  container: string
  // Comes back in the end notice of the source.
  key: string
  // Read all lines of the container, and not only the last tailLines.
  all?: boolean
  // The reader of this container stopped while the container ran. Read the
  // lines after the last line that the stream got from it.
  resume?: boolean
}

// The logs of one pod (pod and containers), or of the containers of many
// pods (sources).
export interface LogRequest {
  context: string
  namespace: string
  pod: string
  containers: string[]
  sources?: LogSource[]
  // The stream stays open when it has no readers, and addLogs can add
  // readers to it.
  open?: boolean
  previous: boolean
  tailLines: number
  follow: boolean
}

export interface LogEvent {
  id: string
  // p: the pod, in a stream of many pods. cut: the line was too long and t
  // has only its start.
  lines?: { p?: string; c: string; t: string; cut?: boolean }[]
  // Lines that the backend dropped before these lines, because they
  // arrived faster than the UI can show them.
  skipped?: number
  // The container of a reader that stopped. In a stream of many pods, pod
  // and source tell which reader it was.
  ended?: string
  pod?: string
  source?: string
  error?: string
  completed?: boolean
}

export interface ContextPrefs {
  alias?: string
  pattern: number
  colors?: string[]
  custom?: boolean
  tags?: string[]
  production?: boolean
}

// How the log view shows structured lines (JSON, logfmt, klog).
export type LogFormat = 'compact' | 'expanded' | 'raw'

export interface Settings {
  theme: 'system' | 'dark' | 'light'
  startup: 'picker' | 'last'
  lastContext: string
  recent: string[]
  contexts: Record<string, ContextPrefs>
  kubeconfigPaths: string[]
  logTail: number
  logWrap: boolean
  logTimestamps: boolean
  logFormat: LogFormat
  namespaces: Record<string, string>
  sidebarWidth: number
  collapsed: Record<string, boolean>
  // Show the short explanation of a kind above its list.
  kindNotes: boolean
}

export interface Amount {
  capacity: number
  allocatable: number
  requests: number
  limits: number
  usage: number
}

export interface Summary {
  nodes: { name: string; ready: boolean; roles: string; cpu: Amount; memory: Amount; pods: Amount }[]
  cpu: Amount
  memory: Amount
  pods: Amount
  metricsAvailable: boolean
  metricsError: string
  hot: { namespace: string; pod: string; container: string; resource: string; usage: number; limit: number }[]
}

// The objects of one kind in a namespace (see namespace.go). rows is the
// first page of the list. count is the number of all objects. more: the
// namespace has more objects than count.
export interface NamespaceKind {
  key: string
  columns: Column[] | null
  rows: Row[] | null
  count: number
  more?: boolean
  // The kind could not be listed. rows is then empty.
  error?: string
}

export interface NamespaceObjects {
  namespace: string
  kinds: NamespaceKind[]
  scanned: number
}

export interface SearchItem {
  key: string
  namespace: string
  name: string
}

export type Page = 'health' | 'capacity' | 'list' | 'detail'

export interface ClusterRoute {
  view: 'cluster'
  ctx: string
  page: Page
  key?: string
  ns?: string
  name?: string
  tab?: string
  container?: string
  previous?: boolean
}

export type Route = { view: 'home' } | ClusterRoute
