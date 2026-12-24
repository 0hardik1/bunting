import { api, errText, events, wireEvents } from './api'
import { flagFor, type FlagSpec } from './flags'
import { forgetContext } from './livetable.svelte'
import type {
  ClusterInfo,
  ClusterRoute,
  ContextInfo,
  ContextPrefs,
  Kind,
  ProbeResult,
  Route,
  Settings,
} from './types'

const DEFAULT_SETTINGS: Settings = {
  theme: 'system',
  startup: 'picker',
  lastContext: '',
  recent: [],
  contexts: {},
  kubeconfigPaths: [],
  logTail: 500,
  logWrap: true,
  logTimestamps: true,
  logFormat: 'compact',
  namespaces: {},
  sidebarWidth: 232,
  collapsed: {},
  kindNotes: true,
  insights: {
    enabled: true,
    auth: 'login',
    model: 'sonnet',
    chatModel: 'sonnet',
    pauseAt: 80,
    notify: false,
    ignoredNamespaces: ['kube-system', 'kube-public', 'kube-node-lease'],
    packs: {
      ops: { enabled: true, intervalMin: 5, model: '', instructions: '' },
      apps: { enabled: true, intervalMin: 5, model: '', instructions: '' },
      security: { enabled: true, intervalMin: 60, model: '', instructions: '' },
      capacity: { enabled: true, intervalMin: 30, model: '', instructions: '' },
      upgrade: { enabled: true, intervalMin: 360, model: '', instructions: '' },
    },
    clusters: {},
  },
}

export type Probe = ProbeResult | 'checking'

class AppState {
  ready = $state(false)
  settings = $state<Settings>({ ...DEFAULT_SETTINGS })
  contexts = $state.raw<ContextInfo[]>([])
  files = $state.raw<string[]>([])
  contextsError = $state('')
  loadingContexts = $state(true)
  probes = $state<Record<string, Probe>>({})

  route = $state<Route>({ view: 'home' })
  backStack = $state.raw<Route[]>([])
  fwdStack = $state.raw<Route[]>([])

  clusters = $state<Record<string, ClusterInfo>>({})
  connecting = $state<Record<string, boolean>>({})
  connectErrors = $state<Record<string, string>>({})

  paletteOpen = $state(false)
  settingsOpen = $state(false)
  settingsSection = $state('general')
  customizing = $state<string | null>(null)
  switcherOpen = $state(false)
  now = $state(Date.now())
  systemDark = $state(true)

  private lastRoute: Record<string, ClusterRoute> = {}
  private saveTimer: ReturnType<typeof setTimeout> | null = null

  async init() {
    wireEvents()
    // The clock for relative times ("5m ago"). It stops while the window is
    // hidden, because each tick makes the visible times render again.
    setInterval(() => {
      if (!document.hidden) this.now = Date.now()
    }, 1000)
    document.addEventListener('visibilitychange', () => {
      if (!document.hidden) this.now = Date.now()
    })
    const mq = window.matchMedia('(prefers-color-scheme: dark)')
    this.systemDark = mq.matches
    mq.addEventListener('change', (e) => (this.systemDark = e.matches))
    events.onProbe((p) => {
      this.probes[p.context] = p
    })
    try {
      const s = await api.getSettings()
      this.settings = { ...DEFAULT_SETTINGS, ...s }
    } catch {
      // Keep defaults when the backend is not available.
    }
    await this.loadContexts()
    this.ready = true
    if (this.settings.startup === 'last' && this.settings.lastContext) {
      if (this.contexts.some((c) => c.name === this.settings.lastContext)) {
        this.openContext(this.settings.lastContext)
      }
    }
  }

  async loadContexts() {
    this.loadingContexts = true
    try {
      const l = await api.listContexts()
      this.contexts = l.contexts ?? []
      this.files = l.files ?? []
      this.contextsError = l.error ?? ''
    } catch (e) {
      this.contextsError = errText(e)
    }
    this.loadingContexts = false
    this.probeAll()
  }

  probeAll() {
    const names = this.contexts.map((c) => c.name)
    for (const n of names) this.probes[n] = 'checking'
    if (names.length) api.probeContexts(names).catch(() => {})
  }

  get theme(): 'dark' | 'light' {
    if (this.settings.theme === 'system') return this.systemDark ? 'dark' : 'light'
    return this.settings.theme
  }

  // ---- settings ----
  saveSettings() {
    if (this.saveTimer) clearTimeout(this.saveTimer)
    this.saveTimer = setTimeout(() => {
      api.saveSettings($state.snapshot(this.settings) as Settings).catch(() => {})
    }, 250)
  }

  prefs(ctx: string): ContextPrefs | undefined {
    return this.settings.contexts[ctx]
  }

  setPrefs(ctx: string, p: ContextPrefs) {
    this.settings.contexts[ctx] = p
    this.saveSettings()
  }

  flag(ctx: string): FlagSpec {
    return flagFor(ctx, this.settings.contexts[ctx])
  }

  displayName(ctx: string): string {
    return this.settings.contexts[ctx]?.alias || ctx
  }

  isProduction(ctx: string): boolean {
    return !!this.settings.contexts[ctx]?.production
  }

  namespace(ctx: string): string {
    return this.settings.namespaces[ctx] ?? ''
  }

  setNamespace(ctx: string, ns: string) {
    this.settings.namespaces[ctx] = ns
    this.saveSettings()
  }

  // ---- navigation ----
  navigate(r: Route, opts: { replace?: boolean } = {}) {
    if (sameRoute(r, this.route)) return
    if (!opts.replace) {
      this.backStack = [...this.backStack.slice(-80), this.route]
      this.fwdStack = []
    }
    this.route = r
    if (r.view === 'cluster') this.lastRoute[r.ctx] = r
  }

  back() {
    const prev = this.backStack.at(-1)
    if (!prev) return
    this.backStack = this.backStack.slice(0, -1)
    this.fwdStack = [...this.fwdStack, this.route]
    this.route = prev
    if (prev.view === 'cluster') this.lastRoute[prev.ctx] = prev
  }

  forward() {
    const next = this.fwdStack.at(-1)
    if (!next) return
    this.fwdStack = this.fwdStack.slice(0, -1)
    this.backStack = [...this.backStack, this.route]
    this.route = next
    if (next.view === 'cluster') this.lastRoute[next.ctx] = next
  }

  goHome() {
    this.navigate({ view: 'home' })
  }

  openContext(name: string) {
    const r = this.lastRoute[name] ?? { view: 'cluster', ctx: name, page: 'health' }
    this.navigate(r)
    // Keep positions stable so that ⌘1 to ⌘9 and the rail do not move. A new
    // context goes at the end; when the list is full, the oldest one leaves.
    if (!this.settings.recent.includes(name)) this.settings.recent = [...this.settings.recent, name].slice(-9)
    this.settings.lastContext = name
    this.saveSettings()
    this.ensureConnected(name)
  }

  forgetRecent(name: string) {
    this.settings.recent = this.settings.recent.filter((n) => n !== name)
    this.saveSettings()
  }

  get currentCtx(): string | null {
    return this.route.view === 'cluster' ? this.route.ctx : null
  }

  async ensureConnected(name: string, refresh = false) {
    if (this.clusters[name] && !refresh) return
    if (this.connecting[name]) return
    this.connecting[name] = true
    this.connectErrors[name] = ''
    try {
      const info = await api.connect(name, refresh)
      if (refresh) forgetContext(name)
      this.clusters[name] = info
    } catch (e) {
      this.connectErrors[name] = errText(e)
    } finally {
      this.connecting[name] = false
    }
  }

  async reconnect(name: string) {
    delete this.clusters[name]
    forgetContext(name)
    await api.disconnect(name).catch(() => {})
    await this.ensureConnected(name, true)
  }

  kind(ctx: string, key: string): Kind | undefined {
    return this.clusters[ctx]?.kinds.find((k) => k.key === key)
  }

  // Find the kind for an owner reference or another typed reference.
  kindFor(ctx: string, apiVersion: string, kind: string): Kind | undefined {
    const group = apiVersion.includes('/') ? apiVersion.split('/')[0] : ''
    return this.clusters[ctx]?.kinds.find((k) => k.kind === kind && k.group === group)
  }

  openObject(ctx: string, key: string, ns: string, name: string, tab?: string, container?: string) {
    this.navigate({ view: 'cluster', ctx, page: 'detail', key, ns, name, tab: tab ?? 'overview', container })
  }

  openList(ctx: string, key: string) {
    this.navigate({ view: 'cluster', ctx, page: 'list', key })
  }

  // Open an object from a typed reference such as an owner reference.
  openRef(ctx: string, ref: { apiVersion?: string; kind: string; name: string; namespace?: string }, fallbackNs = '') {
    const k = this.kindFor(ctx, ref.apiVersion ?? 'v1', ref.kind) ?? this.clusters[ctx]?.kinds.find((x) => x.kind === ref.kind)
    if (!k) return
    this.openObject(ctx, k.key, k.namespaced ? ref.namespace || fallbackNs : '', ref.name)
  }

  canOpenRef(ctx: string, kind: string): boolean {
    return !!this.clusters[ctx]?.kinds.some((x) => x.kind === kind)
  }
}

export function sameRoute(a: Route, b: Route): boolean {
  if (a.view !== b.view) return false
  if (a.view === 'home' || b.view === 'home') return true
  return (
    a.ctx === b.ctx &&
    a.page === b.page &&
    a.key === b.key &&
    a.ns === b.ns &&
    a.name === b.name &&
    (a.tab ?? 'overview') === (b.tab ?? 'overview') &&
    a.container === b.container
  )
}

export const app = new AppState()
