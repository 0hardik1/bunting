// Live tables: a list from the API server, then changes from a watch.
//
// Tables stay in a cache. When a view opens again, the last rows show at
// once while the watch catches up. A table that no view uses stops its
// watch after a grace period, so quick back-and-forth costs nothing.
import { api, errText, events } from './api'
import type { Column, Row, SubEvent, TableRequest } from './types'

const GRACE_MS = 30_000
const MAX_CACHED = 48

export type TableStatus = 'loading' | 'live' | 'reconnecting' | 'error'

export class LiveTable {
  rows = $state.raw<Row[]>([])
  columns = $state.raw<Column[]>([])
  status = $state<TableStatus>('loading')
  error = $state('')
  loaded = $state(false)

  refs = 0
  lastUsed = Date.now()
  private id: string | null = null
  private off: (() => void) | null = null
  private running = false
  private idleTimer: ReturnType<typeof setTimeout> | null = null
  private gen = 0

  constructor(
    public cacheKey: string,
    public req: TableRequest,
  ) {}

  async start() {
    if (this.running) return
    this.running = true
    const gen = ++this.gen
    this.status = 'loading'
    this.error = ''
    try {
      const res = await api.subscribe(this.req)
      if (gen !== this.gen || !this.running) {
        api.unsubscribe(res.id)
        events.drop(res.id)
        return
      }
      this.id = res.id
      this.columns = res.table.columns ?? []
      this.rows = res.table.rows ?? []
      this.loaded = true
      this.status = 'live'
      this.off = events.onSub(res.id, (e) => this.apply(e))
    } catch (e) {
      if (gen !== this.gen) return
      this.running = false
      this.status = 'error'
      this.error = errText(e)
      this.loaded = true
    }
  }

  stop() {
    this.gen++
    this.running = false
    this.off?.()
    this.off = null
    if (this.id) api.unsubscribe(this.id).catch(() => {})
    this.id = null
  }

  retry() {
    this.stop()
    this.start()
  }

  private apply(e: SubEvent) {
    if (e.reset) {
      this.columns = e.reset.columns ?? this.columns
      this.rows = e.reset.rows ?? []
    }
    if (e.status) this.status = e.status === 'reconnecting' ? 'reconnecting' : 'live'
    if (e.error && e.status === 'reconnecting') this.error = e.error
    if (e.status === 'live') this.error = ''
    if ((e.upserts && e.upserts.length) || (e.deletes && e.deletes.length)) {
      const del = new Set(e.deletes ?? [])
      const ups = new Map<string, Row>()
      for (const r of e.upserts ?? []) ups.set(r.uid, r)
      const next: Row[] = []
      for (const r of this.rows) {
        if (del.has(r.uid)) continue
        const u = ups.get(r.uid)
        if (u) {
          next.push(u)
          ups.delete(r.uid)
        } else next.push(r)
      }
      for (const r of ups.values()) next.push(r)
      this.rows = next
      if (this.status === 'reconnecting') this.status = 'live'
    }
  }

  hold() {
    this.refs++
    this.lastUsed = Date.now()
    if (this.idleTimer) {
      clearTimeout(this.idleTimer)
      this.idleTimer = null
    }
    if (!this.running) this.start()
  }

  release() {
    this.refs = Math.max(0, this.refs - 1)
    this.lastUsed = Date.now()
    if (this.refs === 0) {
      this.idleTimer = setTimeout(() => {
        this.idleTimer = null
        if (this.refs === 0) this.stop()
      }, GRACE_MS)
    }
  }
}

const cache = new Map<string, LiveTable>()

export function tableKey(req: TableRequest): string {
  return [
    req.context,
    req.key,
    req.namespace ?? '',
    req.labelSelector ?? '',
    req.fieldSelector ?? '',
    req.includeObject ? 1 : 0,
    req.yaml ? 1 : 0,
    req.reveal ? 1 : 0,
  ].join('|')
}

export function acquire(req: TableRequest): LiveTable {
  const k = tableKey(req)
  let t = cache.get(k)
  if (!t) {
    t = new LiveTable(k, req)
    cache.set(k, t)
    trim()
  }
  t.hold()
  return t
}

export function release(t: LiveTable) {
  t.release()
}

// Drop tables of a context, for example after a reconnect.
export function forgetContext(ctx: string) {
  for (const [k, t] of cache) {
    if (t.req.context === ctx) {
      t.stop()
      cache.delete(k)
    }
  }
}

function trim() {
  if (cache.size <= MAX_CACHED) return
  const idle = [...cache.values()].filter((t) => t.refs === 0).sort((a, b) => a.lastUsed - b.lastUsed)
  while (cache.size > MAX_CACHED && idle.length) {
    const t = idle.shift()!
    t.stop()
    cache.delete(t.cacheKey)
  }
}
