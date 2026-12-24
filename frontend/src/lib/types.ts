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
  insights: InsightsSettings
}

// ---- Insights (see insights_types.go and settings.go) ----
export type Pack = 'ops' | 'apps' | 'security' | 'capacity' | 'upgrade'
export type Severity = 'critical' | 'warning' | 'info'

export interface PackSettings {
  enabled: boolean
  intervalMin: number
  // Empty: the model of InsightsSettings.
  model: string
  instructions: string
}

export interface ClusterInsights {
  ai: boolean
  // The AI can get the logs of pods: in the chat, and in the findings of the
  // Apps pack.
  logs: boolean
  // The namespaces whose app logs Bunting reads on this Mac.
  watch?: string[]
  // Changes for this cluster. A field that is not there keeps the default.
  packs?: Partial<Record<Pack, Partial<PackSettings>>>
}

export interface InsightsSettings {
  enabled: boolean
  auth: 'login' | 'apiKey'
  model: string
  chatModel: string
  // Percent of a plan limit. 0: the loop never pauses.
  pauseAt: number
  notify: boolean
  ignoredNamespaces: string[]
  packs: Record<Pack, PackSettings>
  clusters: Record<string, ClusterInsights>
}

export interface ObjectRef {
  key: string
  kind: string
  namespace?: string
  name: string
  note?: string
}

// A text that the user can copy. Bunting never runs it.
export interface Fix {
  label: string
  lang: 'sh' | 'yaml'
  text: string
  // The command or the YAML changes the cluster.
  changes?: boolean
  note?: string
}

export interface Snooze {
  // Empty: the user accepted the risk.
  until?: string
  reason?: string
  severity: Severity
  at: string
}

export interface Finding {
  id: string
  check: string
  pack: Pack
  severity: Severity
  title: string
  detail: string
  namespace?: string
  // The first 50 objects. count is the number of all objects.
  objects: ObjectRef[] | null
  count: number
  evidence?: string[]
  fixes?: Fix[]
  firstSeen?: string
  lastSeen?: string
  resolvedAt?: string
  // The finding appeared after the user last looked at the page.
  new?: boolean
  snooze?: Snooze
}

export interface AnalysisGroup {
  title: string
  cause: string
  confidence: 'confirmed' | 'likely' | 'possible'
  steps: string[] | null
  // IDs of findings.
  findings: string[] | null
}

export interface Analysis {
  headline: string
  summary: string
  groups: AnalysisGroup[] | null
  model: string
  at: string
}

export interface PackReport {
  pack: Pack
  enabled: boolean
  intervalMin: number
  model: string
  lastRun?: string
  nextRun?: string
  // The number of checks that ran.
  checks: number
  skipped?: { check: string; title: string; reason: string }[]
  error?: string
  analysis?: Analysis
  // The findings changed after the analysis.
  stale?: boolean
  // The pack is on, but the user must select what it looks at. enabled is
  // false then.
  setup?: boolean
  aiRunning?: boolean
  aiError?: string
}

// CPU is in cores and memory in bytes.
export interface ClusterStats {
  version: string
  nodes: number
  nodesReady: number
  namespaces: number
  pods: number
  podsReady: number
  workloads: number
  workloadsReady: number
  cpuAllocatable: number
  cpuRequests: number
  cpuUsage: number
  memAllocatable: number
  memRequests: number
  memUsage: number
  metricsAvailable: boolean
}

// The use of the plan limits, from 0 to 1.
export interface AIUsage {
  known: boolean
  fiveHour: number
  fiveHourReset?: string
  week: number
  weekReset?: string
  at?: string
}

export interface InsightsReport {
  context: string
  running: boolean
  packs: PackReport[]
  // The active, the snoozed and the resolved findings.
  findings: Finding[]
  stats?: ClusterStats
  // Why the loop does not run.
  paused?: string
  ai: boolean
  // Why the loop does not call the AI now.
  aiPaused?: string
  usage: AIUsage
}

export interface AIStatus {
  available: boolean
  path: string
  version: string
  signedIn: boolean
  plan: string
  hasApiKey: boolean
  error?: string
}

export interface ChatAttachment {
  label: string
  text: string
}

export interface ChatMessage {
  role: 'user' | 'assistant'
  text: string
  attachments?: ChatAttachment[]
}

export interface ChatRequest {
  context: string
  id: string
  text: string
  attachments: ChatAttachment[]
  history: ChatMessage[]
  model: string
}

export interface ChatEvent {
  id: string
  type: 'text' | 'tool' | 'done' | 'error'
  text?: string
  tool?: string
  detail?: string
  model?: string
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

export type Page = 'health' | 'insights' | 'capacity' | 'list' | 'detail'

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
