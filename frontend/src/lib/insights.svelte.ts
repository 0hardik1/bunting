import { api, errText, events } from './api'
import { app } from './state.svelte'
import type { AIStatus, ChatAttachment, ChatEvent, ClusterInsights, Finding, InsightsReport, Pack, PackSettings } from './types'

export const PACKS: { id: Pack; label: string; about: string }[] = [
  { id: 'ops', label: 'Ops', about: 'Things that are broken now: crashes, pending pods and volumes, nodes, certificates.' },
  { id: 'apps', label: 'Apps', about: 'The logs of the apps in the namespaces that you select: crashes, repeated errors, failed requests.' },
  { id: 'security', label: 'Security', about: 'Risky settings: privileged pods, wide access rights, open namespaces.' },
  { id: 'capacity', label: 'Capacity', about: 'Requests, limits and usage: what is full, what is too large.' },
  { id: 'upgrade', label: 'Upgrade', about: 'What blocks the next Kubernetes upgrade: removed APIs, versions, disruption budgets.' },
]

// One message on the screen. A message of the assistant grows while the
// answer arrives. steps are the things that the AI read for the answer.
export interface ChatEntry {
  role: 'user' | 'assistant'
  text: string
  attachments?: ChatAttachment[]
  // at is the length of the text when the step started.
  steps?: { tool: string; detail: string; at: number }[]
  error?: string
  // The user stopped the answer.
  stopped?: boolean
  model?: string
}

// The conversation of one cluster. It stays while the app runs and is not
// saved to the disk.
export interface Chat {
  id: string
  entries: ChatEntry[]
  // Things that go with the next message.
  attachments: ChatAttachment[]
  draft: string
  busy: boolean
  // The user selected one more thing than a message can have.
  full: boolean
}

let chatSeq = 0

function newChat(): Chat {
  return { id: `c${Date.now()}-${++chatSeq}`, entries: [], attachments: [], draft: '', busy: false, full: false }
}

const MAX_ATTACHMENT = 4000
export const MAX_ATTACHMENTS = 10

class InsightsState {
  reports = $state<Record<string, InsightsReport>>({})
  errors = $state<Record<string, string>>({})
  chats = $state<Record<string, Chat>>({})
  chatOpen = $state(false)
  // Each change moves the focus to the text field of the chat.
  chatFocus = $state(0)
  ai = $state<AIStatus | null>(null)
  // The cluster that the settings section shows. Empty: the defaults.
  settingsCtx = $state('')

  private wired = false
  // The last request to stop an answer. Go can get two requests in the wrong
  // order, so the next question waits for it.
  private stopping: Promise<unknown> = Promise.resolve()

  init() {
    if (this.wired) return
    this.wired = true
    events.onInsights((r) => (this.reports[r.context] = r))
    events.onChat((e) => this.onChat(e))
    events.onOpenInsights((ctx) => this.open(ctx))
  }

  async load(ctx: string) {
    const before = this.reports[ctx]
    try {
      const r = await api.getInsights(ctx)
      // A report that came as an event in the meantime is newer.
      if (this.reports[ctx] === before) this.reports[ctx] = r
      this.errors[ctx] = ''
    } catch (e) {
      this.errors[ctx] = errText(e)
    }
  }

  async loadAI(refresh = false) {
    this.ai = await api.aiStatus(refresh).catch((e) => ({
      available: false, path: '', version: '', signedIn: false, plan: '', hasApiKey: false, error: errText(e),
    }))
  }

  open(ctx: string) {
    app.openContext(ctx)
    app.navigate({ view: 'cluster', ctx, page: 'insights' })
  }

  // The number of critical findings that need attention, for the rail.
  critical(ctx: string): number {
    return this.active(ctx).filter((f) => f.severity === 'critical').length
  }

  active(ctx: string): Finding[] {
    return (this.reports[ctx]?.findings ?? []).filter((f) => !f.resolvedAt && !f.snooze)
  }

  // ---- settings ----
  cluster(ctx: string): ClusterInsights {
    return app.settings.insights.clusters[ctx] ?? { ai: false, logs: false }
  }

  setCluster(ctx: string, change: Partial<ClusterInsights>) {
    app.settings.insights.clusters[ctx] = { ...this.cluster(ctx), ...change }
    app.saveSettings()
  }

  // The namespaces whose app logs Bunting reads.
  watched(ctx: string): string[] {
    return this.cluster(ctx).watch ?? []
  }

  toggleWatch(ctx: string, ns: string) {
    const now = this.watched(ctx)
    const next = now.includes(ns) ? now.filter((n) => n !== ns) : [...now, ns].sort()
    this.setCluster(ctx, { watch: next.length ? next : undefined })
  }

  // The settings of a pack for a cluster: the defaults with its changes.
  pack(ctx: string, pack: Pack): PackSettings {
    return { ...app.settings.insights.packs[pack], ...(this.cluster(ctx).packs?.[pack] ?? {}) }
  }

  // The AI is on for the cluster.
  aiOn(ctx: string): boolean {
    return app.settings.insights.enabled && this.cluster(ctx).ai
  }

  openSettings(ctx = '') {
    this.settingsCtx = ctx
    app.settingsSection = 'insights'
    app.settingsOpen = true
  }

  // ---- chat ----
  chat(ctx: string): Chat {
    if (!this.chats[ctx]) this.chats[ctx] = newChat()
    return this.chats[ctx]
  }

  // Open the chat with something that the user selected. The user writes
  // the question and sends it: nothing goes out from here.
  ask(ctx: string, attachment: ChatAttachment, draft = '') {
    const chat = this.chat(ctx)
    const text = attachment.text.length > MAX_ATTACHMENT ? attachment.text.slice(0, MAX_ATTACHMENT) + '…' : attachment.text
    if (!chat.attachments.some((a) => a.label === attachment.label && a.text === text)) {
      chat.full = chat.attachments.length >= MAX_ATTACHMENTS
      if (!chat.full) chat.attachments.push({ label: attachment.label, text })
    }
    if (!chat.draft) chat.draft = draft
    this.chatOpen = true
    app.navigate({ view: 'cluster', ctx, page: 'insights' })
    this.chatFocus++
  }

  async send(ctx: string, text = '') {
    const chat = this.chat(ctx)
    const body = (text || chat.draft).trim()
    if (!body || chat.busy) return
    const attachments = [...$state.snapshot(chat.attachments)]
    const history = chat.entries.filter((e) => e.text).map((e) => ({ role: e.role, text: e.text, attachments: $state.snapshot(e.attachments) }))
    chat.entries.push({ role: 'user', text: body, attachments }, { role: 'assistant', text: '', steps: [] })
    if (!text) chat.draft = ''
    chat.attachments = []
    chat.busy = true
    await this.stopping
    if (!chat.busy) return
    try {
      await api.chatSend({ context: ctx, id: chat.id, text: body, attachments, history, model: app.settings.insights.chatModel })
    } catch (e) {
      this.onChat({ id: chat.id, type: 'error', text: errText(e) })
    }
  }

  stop(ctx: string) {
    const chat = this.chat(ctx)
    if (!chat.busy) return
    chat.busy = false
    const last = chat.entries.at(-1)
    if (last?.role === 'assistant') last.stopped = true
    this.stopping = api.chatStop(chat.id).catch(() => {})
  }

  clear(ctx: string) {
    const old = this.chats[ctx]
    if (old) api.chatClose(old.id).catch(() => {})
    // What the user did not send yet is not a part of the old conversation.
    this.chats[ctx] = { ...newChat(), draft: old?.draft ?? '', attachments: old?.attachments ?? [] }
  }

  private onChat(e: ChatEvent) {
    const chat = Object.values(this.chats).find((c) => c.id === e.id)
    const last = chat?.entries.at(-1)
    // An event that arrives after a stop belongs to no answer.
    if (!chat || !chat.busy || last?.role !== 'assistant') return
    if (e.type === 'text') last.text += e.text ?? ''
    else if (e.type === 'tool') last.steps?.push({ tool: e.tool ?? '', detail: e.detail ?? '', at: last.text.length })
    else {
      chat.busy = false
      if (e.type === 'error') last.error = e.text || 'The answer stopped with an error.'
      else last.model = e.model
    }
  }
}

export const insights = new InsightsState()
