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

export interface Row {
  uid: string
  name: string
  namespace: string
  created: string
  deleting: boolean
  cells: unknown[]
  labels: Record<string, string> | null
  owners: OwnerRef[] | null
  object?: any
  yaml?: string
}

export interface TableResult {
  context: string
  key: string
  namespace: string
  columns: Column[]
  rows: Row[]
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
}

export interface LogRequest {
  context: string
  namespace: string
  pod: string
  containers: string[]
  previous: boolean
  tailLines: number
  follow: boolean
}

export interface LogEvent {
  id: string
  lines?: { c: string; t: string }[]
  ended?: string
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
  namespaces: Record<string, string>
  sidebarWidth: number
  collapsed: Record<string, boolean>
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
