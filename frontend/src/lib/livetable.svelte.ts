// Live tables: a list from the API server, then changes from a watch.
//
// Tables stay in a cache. When a view opens again, the last rows show at
// once while the watch catches up. A table that no view uses stops its
// watch after a grace period, so quick back-and-forth costs nothing.
//
// Changes do not go to the views one by one. Each table collects them, and
// one scheduler applies the changes of all tables together, at most a few
// times each second. In a busy cluster this keeps the window smooth: the
// views do their work once for many changes.
import { flushSync } from 'svelte'
import { api, errText, events } from './api'
import type { Column, Row, SubEvent, TableRequest, TableResult } from './types'

const GRACE_MS = 30_000
const MAX_CACHED = 48
// A stopped table with many rows gives its memory back after this time.
const PURGE_MS = 5 * 60_000
const PURGE_ROWS = 2000

// The time between two flushes. A flush that takes long makes the next one
// wait longer, so that the updates use at most about 20% of the time.
const MIN_GAP_MS = 150
const MAX_GAP_MS = 2000
const HIDDEN_GAP_MS = 2000
const GAP_FACTOR = 4

// With at most this number of (changes x rows), a flush finds the changed
// rows with a scan of the array. This is faster than a lookup for each row.
const SCAN_LIMIT = 2_000_000
// Marks the place of a deleted row until the array is packed.
const HOLE = {} as Row

export type TableStatus = 'loading' | 'live' | 'reconnecting' | 'error'

export class LiveTable {
  rows = $state.raw<Row[]>([])
  columns = $state.raw<Column[]>([])
  status = $state<TableStatus>('loading')
  error = $state('')
  // The first rows are here.
  loaded = $state(false)
  // All rows are here. A long list arrives page by page: use this, not
  // loaded, before you show a total.
  complete = $state(false)
  // The cluster has more objects than the list can show. The rows are then
  // the first objects only, and counts from them are too small.
  truncated = $state(false)

  refs = 0
  lastUsed = Date.now()
  private id: string | null = null
  private off: (() => void) | null = null
  private running = false
  private idleTimer: ReturnType<typeof setTimeout> | null = null
  private purgeTimer: ReturnType<typeof setTimeout> | null = null
  private gen = 0

  // Changes that wait for the next flush. They are keyed by uid, so the
  // memory stays bounded however long the table waits.
  private pendReset: TableResult | null = null
  private pendUps = new Map<string, Row>()
  private pendDels = new Set<string>()
  private pendComplete = false
  private pendTruncated = false
  private dirty = false
  // The current row of each uid, and the next number for Row.ord.
  private byUid = new Map<string, Row>()
  private ordSeq = 0
  // True while a new list replaces rows from the cache. The old rows stay
  // in view until the new list is complete.
  private staging = false
  // The watch is not connected. Only the status "live" ends this. Changes
  // do not: they can come from before the failure and arrive after it.
  private down = false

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
      this.clearPending()
      const first = res.table.rows ?? []
      if (res.partial && this.rows.length > first.length) {
        this.staging = true
        this.pendReset = res.table
      } else {
        this.columns = res.table.columns ?? []
        this.setRows(first)
        this.complete = !res.partial
        this.truncated = false
      }
      this.loaded = true
      this.status = res.partial ? 'loading' : 'live'
      this.off = events.onSub(res.id, (e) => this.receive(e))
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
    this.clearPending()
  }

  retry() {
    this.stop()
    this.start()
  }

  private clearPending() {
    this.pendReset = null
    this.pendUps.clear()
    this.pendDels.clear()
    this.pendComplete = false
    this.pendTruncated = false
    this.staging = false
    this.down = false
    this.dirty = false
    dirtyTables.delete(this)
  }

  private receive(e: SubEvent) {
    const changes = !!(e.reset || e.complete || e.upserts?.length || e.deletes?.length)
    if (e.status === 'reconnecting') {
      this.down = true
      this.status = 'reconnecting'
      if (e.error) this.error = e.error
    } else if (e.status === 'live') this.down = false
    if (e.reset) {
      // A new full list. Changes from before it have no meaning now.
      this.pendReset = e.reset
      this.pendUps.clear()
      this.pendDels.clear()
      this.pendComplete = true
      this.pendTruncated = !!e.reset.truncated
    }
    for (const r of e.upserts ?? []) {
      this.pendUps.set(r.uid, r)
      this.pendDels.delete(r.uid)
    }
    for (const uid of e.deletes ?? []) {
      this.pendUps.delete(uid)
      this.pendDels.add(uid)
    }
    if (e.complete) {
      this.pendComplete = true
      if (e.truncated) this.pendTruncated = true
    }
    if (!changes) {
      this.markLive()
      return
    }
    if (this.staging && !this.pendComplete) return
    this.staging = false
    this.dirty = true
    // A table that no view shows keeps its changes until a view opens.
    if (this.refs > 0) enqueue(this)
  }

  // Replace all rows.
  private setRows(rows: Row[]) {
    this.byUid.clear()
    for (let i = 0; i < rows.length; i++) {
      rows[i].ord = i
      this.byUid.set(rows[i].uid, rows[i])
    }
    this.ordSeq = rows.length
    this.rows = rows
  }

  // Apply the changes that wait. The scheduler calls this.
  flush() {
    this.dirty = false
    if (this.pendReset) {
      this.columns = this.pendReset.columns ?? this.columns
      this.setRows(this.pendReset.rows ?? [])
      this.pendReset = null
    }
    if (this.pendUps.size || this.pendDels.size) {
      // A row that did not change stays the same object. Views use this to
      // keep the results of their work for each row. A changed row takes
      // the place of the old one. A new row goes to the end.
      const ups = this.pendUps
      const del = this.pendDels
      const byUid = this.byUid
      const rows = this.rows
      let next: Row[]
      if ((ups.size + del.size) * rows.length <= SCAN_LIMIT) {
        // A few changes: find each old row with a fast scan of the array.
        next = rows.slice()
        let holes = false
        for (const [uid, u] of ups) {
          const old = byUid.get(uid)
          const i = old ? next.indexOf(old) : -1
          if (i >= 0) {
            u.ord = old!.ord
            next[i] = u
          } else {
            u.ord = this.ordSeq++
            next.push(u)
          }
          byUid.set(uid, u)
        }
        for (const uid of del) {
          const old = byUid.get(uid)
          const i = old ? next.indexOf(old) : -1
          if (i >= 0) {
            next[i] = HOLE
            holes = true
          }
          byUid.delete(uid)
        }
        if (holes) next = next.filter((r) => r !== HOLE)
      } else {
        // Many changes: one pass over all rows.
        next = []
        for (const r of rows) {
          if (del.has(r.uid)) {
            byUid.delete(r.uid)
            continue
          }
          const u = ups.get(r.uid)
          if (u) {
            u.ord = r.ord
            next.push(u)
            byUid.set(u.uid, u)
            ups.delete(r.uid)
          } else next.push(r)
        }
        for (const u of ups.values()) {
          u.ord = this.ordSeq++
          next.push(u)
          byUid.set(u.uid, u)
        }
      }
      this.rows = next
      ups.clear()
      del.clear()
    }
    if (this.pendComplete) {
      this.pendComplete = false
      this.complete = true
      this.truncated = this.pendTruncated
      this.pendTruncated = false
    }
    this.markLive()
  }

  // The table is live when all rows are here and the watch is connected.
  private markLive() {
    if (!this.complete || this.down || this.status === 'error') return
    this.status = 'live'
    this.error = ''
  }

  hold() {
    this.refs++
    this.lastUsed = Date.now()
    if (this.idleTimer) {
      clearTimeout(this.idleTimer)
      this.idleTimer = null
    }
    if (this.purgeTimer) {
      clearTimeout(this.purgeTimer)
      this.purgeTimer = null
    }
    if (!this.running) this.start()
    else if (this.dirty) enqueue(this)
  }

  release() {
    this.refs = Math.max(0, this.refs - 1)
    this.lastUsed = Date.now()
    if (this.refs === 0) {
      this.idleTimer = setTimeout(() => {
        this.idleTimer = null
        if (this.refs !== 0) return
        this.stop()
        this.purgeTimer = setTimeout(() => this.purge(), PURGE_MS)
      }, GRACE_MS)
    }
  }

  private purge() {
    this.purgeTimer = null
    if (this.refs !== 0 || this.running || this.rows.length <= PURGE_ROWS) return
    this.setRows([])
    this.loaded = false
    this.complete = false
    this.truncated = false
    this.status = 'loading'
  }
}

// ---- the scheduler ----

const dirtyTables = new Set<LiveTable>()
let timer: ReturnType<typeof setTimeout> | null = null
let frame = 0
let nextAt = 0

function enqueue(t: LiveTable) {
  dirtyTables.add(t)
  if (timer !== null || frame) return
  timer = setTimeout(onTimer, Math.max(0, nextAt - performance.now()))
}

function onTimer() {
  timer = null
  if (document.hidden) return run()
  // Do the work at the start of a frame. A hidden window gets no frames,
  // thus a timer makes sure that the work is done in all cases.
  frame = requestAnimationFrame(run)
  timer = setTimeout(run, 300)
}

function run() {
  if (timer !== null) clearTimeout(timer)
  if (frame) cancelAnimationFrame(frame)
  timer = null
  frame = 0
  if (!dirtyTables.size) return
  const t0 = performance.now()
  for (const t of dirtyTables) t.flush()
  dirtyTables.clear()
  // Render now, so that the measured time includes the work of the views.
  flushSync()
  const now = performance.now()
  const gap = document.hidden ? HIDDEN_GAP_MS : Math.min(MAX_GAP_MS, Math.max(MIN_GAP_MS, (now - t0) * GAP_FACTOR))
  nextAt = now + gap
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
