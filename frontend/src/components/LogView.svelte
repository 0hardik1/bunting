<script lang="ts">
  import { onDestroy, untrack } from 'svelte'
  import { SvelteMap } from 'svelte/reactivity'
  import Icon from './Icon.svelte'
  import LogDetail from './LogDetail.svelte'
  import VirtualRows from './VirtualRows.svelte'
  import { api, errText, events } from '../lib/api'
  import { selectorString } from '../lib/format'
  import { insights } from '../lib/insights.svelte'
  import { TreeState } from '../lib/jsontree.svelte'
  import { acquire, release, type LiveTable } from '../lib/livetable.svelte'
  import { LogFilter, compileFilter } from '../lib/logfilter'
  import { ansiToHtml, canOpen, noteLine, parseLine, type Level, type LogRecord } from '../lib/logparse'
  import { shortPodName, wantedSources, workloadContainers, type WantedSource } from '../lib/logsources'
  import { app } from '../lib/state.svelte'
  import type { LogEvent, LogFormat, LogSource } from '../lib/types'

  // The view shows the logs of one pod, or of all pods of a workload
  // together. kindKey is the kind of the workload.
  let {
    ctx,
    pod,
    workload,
    kindKey = '',
    initial,
    initialPrevious,
  }: { ctx: string; pod?: any; workload?: any; kindKey?: string; initial?: string; initialPrevious?: boolean } = $props()

  // The view keeps the last lines only, up to these limits.
  const MAX_LINES = 20000
  const MAX_CHARS = 64 * 1024 * 1024
  // While the user reads older lines (the view does not follow the end),
  // no line goes away, so the line that the user reads stays. The view
  // takes new lines until it has this number of lines. Then the new lines
  // wait until the user goes back to the end.
  const HOLD_LINES = 2 * MAX_LINES
  // The time in one frame that the view uses to read new lines.
  const PARSE_MS = 6
  // In raw format, a line shows this number of characters until it is open.
  const RAW_CHARS = 2000

  // With a workload, each line shows its pod.
  const group = untrack(() => !!workload)
  const ns: string = untrack(() => (workload ?? pod).metadata.namespace)
  const name: string = untrack(() => (workload ?? pod).metadata.name)
  // A stream of many pods has at most this number of readers.
  const MAX_SOURCES = 50
  // "All lines" of many pods is too much: the view keeps the last lines
  // only. This is the largest number of lines to load from each container.
  const GROUP_TAIL = 5000
  // The first lines of all containers together stay below the number of
  // lines that the view and the stream can keep. With many containers, each
  // container gives fewer lines than the user selected.
  const FIRST_LINES = 18000

  // ---- The pods of a workload ----

  let selector = $derived(group ? selectorString(workload.spec?.selector) : '')
  let uid = $derived<string>(group ? (workload.metadata?.uid ?? '') : '')
  // A ReplicaSet and a Job own their pods. Other pods can have the same
  // labels.
  const owned = untrack(() => kindKey === 'replicasets.apps' || kindKey === 'jobs.batch')
  let podTable = $state<LiveTable | null>(null)
  $effect(() => {
    if (!group || !selector) return
    // With the objects, because the status of each container is necessary.
    const t = acquire({ context: ctx, key: 'pods', namespace: ns, labelSelector: selector, includeObject: true })
    podTable = t
    return () => release(t)
  })
  let pods = $derived.by((): any[] => {
    const out: any[] = []
    for (const r of podTable?.rows ?? []) {
      if (owned && !r.owners?.some((o) => o.uid === uid)) continue
      if (r.object) out.push(r.object)
    }
    return out
  })
  // The stream starts when all pods are here, so that it starts with the
  // last lines of all of them.
  let podState = $derived<'ready' | 'wait' | 'error'>(!group ? 'ready' : !selector || podTable?.status === 'error' ? 'error' : podTable?.complete ? 'ready' : 'wait')

  interface C {
    name: string
    init: boolean
    restarts: number
  }
  let containers = $derived.by((): C[] => {
    if (group) return workloadContainers(workload.spec?.template?.spec, pods).map((c) => ({ ...c, restarts: 0 }))
    const st = new Map<string, any>()
    for (const s of [...(pod.status?.initContainerStatuses ?? []), ...(pod.status?.containerStatuses ?? []), ...(pod.status?.ephemeralContainerStatuses ?? [])])
      st.set(s.name, s)
    return [
      ...(pod.spec?.initContainers ?? []).map((c: any) => ({ name: c.name, init: true, restarts: st.get(c.name)?.restartCount ?? 0 })),
      ...(pod.spec?.containers ?? []).map((c: any) => ({ name: c.name, init: false, restarts: st.get(c.name)?.restartCount ?? 0 })),
      ...(pod.spec?.ephemeralContainers ?? []).map((c: any) => ({ name: c.name, init: false, restarts: 0 })),
    ]
  })

  const mains: string[] = untrack(() => ((group ? workload.spec?.template?.spec : pod.spec)?.containers ?? []).map((c: any) => c.name))
  // A workload shows all its containers at the start. The user can select
  // one container, for example to follow only the main container.
  let container = $state<string>(untrack(() => initial) ?? (group && mains.length > 1 ? '*' : (mains[0] ?? '')))
  let previous = $state(untrack(() => !group && !!initialPrevious))
  let tail = $state(group ? app.settings.logTail || GROUP_TAIL : app.settings.logTail)
  let filter = $state('')
  let levelFilter = $state<'all' | 'warn' | 'error'>('all')
  let records = $state.raw<LogRecord[]>([])
  let status = $state<'connecting' | 'streaming' | 'done' | 'error'>('connecting')
  let message = $state('')
  let ended = $state<string[]>([])
  // The view follows the end of the log until the user scrolls up.
  let follow = $state(true)
  let unseen = $state(0)
  let skipped = $state(0)
  // True while new lines wait because the user reads older lines and the
  // view is full. waiting is the number of these lines.
  let held = $state(false)
  let waiting = $state(0)
  // The number of notes (lines from Bunting itself) in records.
  let noteCount = $state(0)
  let errors = $state(0)
  let warns = $state(0)
  let width = $state(0)
  let list: { scrollToEnd(): void; reset(): void } | undefined = $state()
  let generation = 0

  let wrap = $derived(app.settings.logWrap)
  let showTs = $derived(app.settings.logTimestamps)
  let fmt = $derived<LogFormat>(app.settings.logFormat ?? 'compact')
  let multi = $derived(container === '*')
  let restarted = $derived(containers.find((c) => c.name === container)?.restarts ?? 0)

  let streamId: string | null = null
  let off: (() => void) | null = null

  // ---- The readers of a workload ----
  //
  // The stream has one reader for each container instance. When a pod
  // starts in a rollout, or a container starts again, the view adds a
  // reader to the stream. A reader stops by itself when its container
  // stops. A reader also stops when its connection breaks, for example
  // when a kubelet or the API server starts again. The container still
  // runs then, and the view starts the reader again from the last line.

  // The instances that got a reader.
  let started = new Set<string>()
  // The readers that are open.
  let open = new Map<string, WantedSource>()
  // The instances that were there when the stream started, and those that
  // the view saw later. A new instance gives all its lines.
  let known = new Set<string>()
  // When the reader of an instance stopped, and when it started.
  let endedAt = new Map<string, number>()
  let openedAt = new Map<string, number>()
  // How many times the view started the reader of an instance again, one
  // after the other. Each time, it waits longer.
  let tries = new Map<string, number>()
  // The number of instances that each container of each pod had. More than
  // one: the container started again.
  let runs = new Map<string, number>()
  // The pods that got a reader in this stream.
  let followed = new Set<string>()
  let podCount = $state(0)
  let sourceCount = $state(0)
  // Instances with no reader because of MAX_SOURCES.
  let over = $state(0)
  // Instances that run, but their reader stopped and a new reader stopped
  // again: the connection does not come back.
  let lost = $state(0)
  let lostTimer = 0
  // A reader stops a short time before the pod shows that its container
  // stopped. After this time, a container that still runs lost its reader.
  const LOST_MS = 5000
  // A reader that stayed open for this time was good: forget its tries.
  const GOOD_MS = 60_000

  // The text of the footer: how many pods have an open log. A pod has no
  // open log before its container starts and after it stops.
  let streamText = $derived.by(() => {
    const all = pods.length
    if (!all) return 'No pods'
    const of = podCount === all ? '' : ` of ${all.toLocaleString()}`
    return `Streaming ${podCount.toLocaleString()}${of} ${all === 1 ? 'pod' : 'pods'}`
  })

  // The sources that need a reader now. first: the stream starts.
  function pick(first: boolean): LogSource[] {
    const add: LogSource[] = []
    const now = Date.now()
    let waiting = 0
    let broken = 0
    let resumed = 0
    // The time until the next reader can start again.
    let wake = Infinity
    for (const s of wantedSources(pods, container)) {
      const fresh = !first && !known.has(s.key)
      known.add(s.key)
      if (started.has(s.key)) {
        const end = endedAt.get(s.key)
        if (!s.running || end === undefined) continue
        // The reader stopped and the container runs: the connection broke.
        const n = tries.get(s.key) ?? 0
        const wait = end + LOST_MS * 2 ** Math.min(n, 4) - now
        if (wait > 0 || open.size >= MAX_SOURCES) {
          wake = Math.min(wake, wait > 0 ? wait : LOST_MS)
          // A new reader stopped again: the footer shows this container.
          if (n) broken++
          continue
        }
        tries.set(s.key, n + 1)
        endedAt.delete(s.key)
        open.set(s.key, s)
        openedAt.set(s.key, now)
        add.push({ pod: s.pod, container: s.container, key: s.key, resume: true })
        if (!n) resumed++
        continue
      }
      if (open.size >= MAX_SOURCES) {
        waiting++
        continue
      }
      started.add(s.key)
      open.set(s.key, s)
      openedAt.set(s.key, now)
      add.push({ pod: s.pod, container: s.container, key: s.key, all: fresh })
      // One note for a new pod, and one for a container that started
      // again. The other containers of a new pod get no note of their own.
      const id = `${s.pod}/${s.container}`
      const run = (runs.get(id) ?? 0) + 1
      runs.set(id, run)
      if (!first) {
        if (run > 1) queue.push({ note: `${s.container} in ${s.pod} started again` })
        else if (!followed.has(s.pod)) queue.push({ note: `Following ${s.pod}` })
      }
      followed.add(s.pod)
    }
    if (resumed) queue.push({ note: resumed === 1 ? 'Connecting again to the log of 1 container' : `Connecting again to the logs of ${resumed.toLocaleString()} containers` })
    over = waiting
    lost = broken
    sourceCount = open.size
    podCount = new Set([...open.values()].map((s) => s.pod)).size
    clearTimeout(lostTimer)
    if (wake < Infinity) lostTimer = window.setTimeout(sync, wake + 100)
    return add
  }

  // The reader of an instance stopped.
  function closeSource(key: string | undefined) {
    if (!key || !open.delete(key)) return
    const now = Date.now()
    endedAt.set(key, now)
    if (now - (openedAt.get(key) ?? now) >= GOOD_MS) tries.delete(key)
  }

  // Add readers for the container instances that are new.
  function sync() {
    if (!group || !streamId) return
    const add = pick(false)
    if (!add.length) return
    api.addLogs(streamId, add).catch(() => {})
    schedule()
  }

  // A pod that stops, or that is not in the list. All its readers stop, and
  // one note tells of that.
  function stopping(podName: string): boolean {
    const p = pods.find((x) => x.metadata?.name === podName)
    return !p || !!p.metadata.deletionTimestamp
  }
  function hasReader(podName: string): boolean {
    for (const s of open.values()) if (s.pod === podName) return true
    return false
  }

  $effect(() => {
    pods
    untrack(sync)
  })

  // ---- New lines ----
  //
  // The lines of the stream go into a queue. One time for each frame, the
  // view reads lines from the queue for a short time and shows them. Thus a
  // fast stream cannot stop the window: the queue gets longer, and when it
  // has more lines than the view can keep, the oldest lines in it are
  // dropped before any work is done on them.
  type Item =
    | { p?: string; c: string; t: string; cut?: boolean }
    | { skipped: number }
    | { ended: string; error?: string; pod?: string; source?: string }
    | { note: string }
    | { completed: true }
  let queue: Item[] = []
  let head = 0
  let queuedLines = 0
  let queuedChars = 0
  // Lines that were dropped from the queue while the view was held.
  let gap = 0
  let chars = 0
  let frame = 0
  let timer = 0

  function schedule() {
    if (frame || timer) return
    frame = requestAnimationFrame(run)
    // A window that is hidden gets no frames.
    timer = window.setTimeout(run, 300)
  }

  function unschedule() {
    cancelAnimationFrame(frame)
    clearTimeout(timer)
    frame = timer = 0
  }

  // Keep the queue in the limits of the view: drop its oldest lines. The
  // view cannot keep more lines than that, so no work is done on them.
  // Returns the number of lines that were dropped.
  function trimQueue(): number {
    if (queuedLines <= MAX_LINES && queuedChars <= MAX_CHARS) return 0
    const keep: Item[] = []
    let dropped = 0
    let i = head
    for (; i < queue.length && (queuedLines > MAX_LINES || queuedChars > MAX_CHARS); i++) {
      const it = queue[i]
      if ('t' in it) {
        queuedLines--
        queuedChars -= it.t.length
        dropped++
      } else if ('skipped' in it) dropped += it.skipped
      else keep.push(it)
    }
    queue = keep.concat(queue.slice(i))
    head = 0
    return dropped
  }

  const gapText = (n: number) => `${n.toLocaleString()} lines are not here. The container wrote lines faster than Bunting can show them.`

  function run() {
    unschedule()
    const dropped = trimQueue()
    if (!follow && (records.length >= HOLD_LINES || chars >= MAX_CHARS)) {
      // The view is full and the user reads older lines.
      gap += dropped
      held = true
      waiting = queuedLines + gap
      return
    }
    const t0 = performance.now()
    const add: LogRecord[] = []
    if (gap) {
      skipped += gap
      add.push(noteLine(gapText(gap)))
      gap = 0
    }
    let completed = false
    let closed = false
    // The readers that stopped in this pass, for one note if they are many:
    // those that ended, and those that failed with the first error.
    const ends: string[] = []
    const fails: string[] = []
    let n = 0
    while (head < queue.length) {
      const it = queue[head++]
      if ('t' in it) {
        queuedLines--
        queuedChars -= it.t.length
        add.push(parseLine(it.c, it.t, it.cut, it.p))
        if ((++n & 15) === 0 && performance.now() - t0 > PARSE_MS) break
      } else if ('skipped' in it) {
        skipped += it.skipped
        add.push(noteLine(gapText(it.skipped)))
      } else if ('note' in it) {
        add.push(noteLine(it.note, 'info'))
      } else if ('ended' in it) {
        if (!group) {
          ended = [...ended, it.ended]
          if (it.error) message = it.error
          continue
        }
        // The reader of one container of one pod stopped. This is usual
        // in a rollout, so it is a note in the list and the stream goes on.
        closed = true
        closeSource(it.source)
        const p = it.pod ?? ''
        if (stopping(p)) {
          // All readers of the pod stop: one note for the pod.
          if (!hasReader(p)) add.push(noteLine(`The log of ${p} ended`, 'info'))
          continue
        }
        // A reader that the view started again and that stopped again
        // gives no note each time. The footer shows these containers.
        if (it.source && (tries.get(it.source) ?? 0) > 0) continue
        if (it.error) fails.push(`${it.ended} in ${p}: ${it.error}`)
        else ends.push(`${it.ended} in ${p}`)
      } else completed = true
    }
    if (ends.length > 3) add.push(noteLine(`The logs of ${ends.length.toLocaleString()} containers ended`, 'info'))
    else for (const e of ends) add.push(noteLine(`The log of ${e} ended`, 'info'))
    if (fails.length > 3) add.push(noteLine(`The logs of ${fails.length.toLocaleString()} containers stopped. The first error: ${fails[0]}`))
    else for (const e of fails) add.push(noteLine(e))
    // The counts changed, and a source that waited can have a reader now.
    // sync also sets the time to examine if a container that still runs
    // lost its reader.
    if (closed) sync()
    if (head >= queue.length) {
      queue = []
      head = 0
    } else if (head > 8192) {
      queue = queue.slice(head)
      head = 0
    }
    held = false
    waiting = 0
    commit(add)
    if (completed) status = message && !records.length ? 'error' : 'done'
    if (queue.length) schedule()
  }

  function commit(add: LogRecord[]) {
    if (!add.length) return
    let e = 0
    let w = 0
    let notes = 0
    for (const r of add) {
      chars += r.raw.length
      if (r.level === 'error' || r.level === 'fatal') e++
      else if (r.level === 'warn') w++
      if (r.format === 'note') notes++
    }
    const next = records.concat(add)
    // Old lines go away only while the view follows the end.
    let drop = 0
    if (follow) {
      drop = Math.max(0, next.length - MAX_LINES)
      for (let i = 0; i < drop; i++) chars -= next[i].raw.length
      while (chars > MAX_CHARS && drop < next.length - 1) chars -= next[drop++].raw.length
    }
    for (let i = 0; i < drop; i++) {
      const lv = next[i].level
      if (lv === 'error' || lv === 'fatal') e--
      else if (lv === 'warn') w--
      if (next[i].format === 'note') notes--
    }
    records = drop ? next.slice(drop) : next
    if (e) errors += e
    if (w) warns += w
    if (notes) noteCount += notes
    if (!follow) unseen += add.length
    if (drop && (opened.size || trees.size)) forget(records[0].id)
  }

  function onEvent(e: LogEvent) {
    if (e.skipped) queue.push({ skipped: e.skipped })
    if (e.lines?.length) {
      for (const l of e.lines) {
        queue.push(l)
        queuedChars += l.t.length
      }
      queuedLines += e.lines.length
    }
    if (e.ended) queue.push({ ended: e.ended, error: e.error, pod: e.pod, source: e.source })
    if (e.completed) queue.push({ completed: true })
    schedule()
  }

  function stop() {
    off?.()
    off = null
    if (streamId) api.stopLogs(streamId).catch(() => {})
    streamId = null
    unschedule()
    clearTimeout(lostTimer)
    queue = []
    head = 0
    queuedLines = 0
    queuedChars = 0
    gap = 0
  }

  async function start() {
    stop()
    const gen = ++generation
    records = []
    chars = 0
    errors = 0
    warns = 0
    skipped = 0
    held = false
    waiting = 0
    noteCount = 0
    ended = []
    opened.clear()
    trees.clear()
    unseen = 0
    follow = true
    status = 'connecting'
    message = ''
    started = new Set()
    open = new Map()
    known = new Set()
    endedAt = new Map()
    openedAt = new Map()
    tries = new Map()
    runs = new Map()
    followed = new Set()
    podCount = sourceCount = over = lost = 0
    if (group && podState !== 'ready') {
      // The stream starts when the pods are here: see the effect below.
      if (podState === 'error') {
        status = 'error'
        message = selector ? (podTable?.error ?? '') : 'This workload has no pod selector.'
      }
      return
    }
    const names = container === '*' ? containers.filter((c) => !c.init).map((c) => c.name) : [container]
    const sources = group ? pick(true) : []
    const each = Math.min(tail || GROUP_TAIL, Math.max(10, Math.floor(FIRST_LINES / Math.max(1, sources.length))))
    try {
      const id = await api.startLogs(
        group
          ? { context: ctx, namespace: ns, pod: '', containers: [], sources, open: true, previous: false, tailLines: each, follow: true }
          : { context: ctx, namespace: ns, pod: name, containers: names, previous, tailLines: tail, follow: !previous },
      )
      if (gen !== generation) {
        api.stopLogs(id)
        events.drop(id)
        return
      }
      streamId = id
      status = 'streaming'
      off = events.onLogs(id, onEvent)
      // Pods can change while the stream starts.
      sync()
    } catch (e) {
      if (gen !== generation) return
      status = 'error'
      message = errText(e)
    }
  }

  $effect(() => {
    container
    previous
    tail
    podState
    untrack(start)
  })
  onDestroy(stop)

  // ---- Filter ----

  const logFilter = new LogFilter()
  let spec = $derived(compileFilter(filter, levelFilter))
  let filtered = $derived(logFilter.apply(records, spec))
  let lineCount = $derived(records.length - noteCount)
  let shownCount = $derived(filtered === records ? lineCount : filtered.length)

  // ---- Open lines ----
  //
  // In compact format a line shows its message and a few short fields. The
  // user opens a line to see all of it. In expanded format, the lines with
  // fields are open and the user can close a line. opened has the lines
  // that the user opened or closed.
  const opened = new SvelteMap<number, boolean>()
  // The state of the tree of each line that was open. The list removes a
  // line from the page when it scrolls out of view, and the tree must be
  // the same when the line comes back.
  const trees = new Map<number, TreeState>()

  function structured(r: LogRecord): boolean {
    return r.count > 0 || r.rest !== 0
  }
  function openable(r: LogRecord): boolean {
    return canOpen(r) || (fmt === 'raw' && r.format !== 'note' && r.raw.length > RAW_CHARS)
  }
  function isOpen(r: LogRecord): boolean {
    return opened.get(r.id) ?? (fmt === 'expanded' && structured(r))
  }
  function toggle(r: LogRecord) {
    if (openable(r)) opened.set(r.id, !isOpen(r))
  }
  function treeOf(r: LogRecord): TreeState {
    let t = trees.get(r.id)
    if (!t) trees.set(r.id, (t = new TreeState()))
    return t
  }
  // Remove the state of the lines that are not in the view.
  function forget(firstId: number) {
    for (const id of opened.keys()) if (id < firstId) opened.delete(id)
    for (const id of trees.keys()) if (id < firstId) trees.delete(id)
  }

  function setFormat(f: LogFormat) {
    if (f === fmt) return
    opened.clear()
    app.settings.logFormat = f
    app.saveSettings()
  }

  function setSetting(k: 'logWrap' | 'logTimestamps', v: boolean) {
    app.settings[k] = v
    app.saveSettings()
  }

  // The filter button of a value in an open line.
  function filterBy(text: string) {
    filter = text
  }

  // Put one line in the chat. The user selected this line, so this works
  // also when the AI must not read the logs of the cluster.
  function ask(r: LogRecord) {
    const from = r.pod || name
    const lines = [`Log line of the pod ${ns}/${from}, container ${r.container}${previous ? ' (before its last restart)' : ''}`]
    if (r.tsText) lines.push(`Time: ${r.tsText}`)
    insights.ask(ctx, { label: `Log line of ${from}`, text: [...lines, r.text].join('\n') })
  }

  // ---- The list ----

  // The height of one line of text: 12px with a line height of 1.55, and
  // 1px above and below.
  const LINE = 18.6
  const PAD = 2
  // The width of one character, measured in the page.
  let charW = $state(7.25)
  let probe: HTMLSpanElement | undefined = $state()
  $effect(() => {
    const w = probe?.getBoundingClientRect().width
    if (w) charW = w / 40
  })

  // The number of characters of the message in one line of the view, 0 if
  // lines do not wrap.
  let cols = $derived.by(() => {
    if (!wrap) return 0
    let fixed = 44 + 24
    if (showTs) fixed += 12 * charW + 10
    if (multi) fixed += 12 * charW + 10
    if (group) fixed += 16 * charW + 10
    if (fmt !== 'raw') fixed += 3 * charW + 10
    return Math.max(20, Math.floor((width - fixed) / charW))
  })

  // An estimate of the height of a line, for the lines that were not in
  // the page yet. The function reads plain values only: the list calls it
  // for each line.
  let estimate = $derived.by(() => {
    const c = cols
    const raw = fmt === 'raw'
    const exp = fmt === 'expanded'
    return (r: LogRecord) => {
      let lines = 1
      if (c) lines = Math.max(1, Math.ceil((raw ? Math.min(r.raw.length, RAW_CHARS) : r.len + (r.rest ? 12 : 0)) / c))
      if (!raw) lines += r.breaks
      let h = lines * LINE + PAD
      if (exp && (r.count > 0 || r.rest !== 0)) h += 46 + Math.min(r.count + 3, 100) * LINE
      return h
    }
  })

  // The measured heights are of no use after these change.
  $effect(() => {
    wrap
    showTs
    fmt
    multi
    untrack(() => list?.reset())
  })

  $effect(() => {
    if (!follow) return
    unseen = 0
    // The lines that waited go into the view, and old lines go away again.
    untrack(() => {
      if (held || queue.length) schedule()
    })
  })

  function jumpLatest() {
    follow = true
    list?.scrollToEnd()
  }

  const LV: Record<Level, string> = { fatal: 'FTL', error: 'ERR', warn: 'WRN', info: 'INF', debug: 'DBG', trace: 'TRC', '': '' }

  const p2 = (n: number, l = 2) => String(n).padStart(l, '0')
  // The start and the end of the local day, to show the date only for
  // lines of other days.
  let dayStart = 0
  let dayEnd = 0
  function fmtTime(ms: number): string {
    if (!ms) return ''
    const d = new Date(ms)
    const t = `${p2(d.getHours())}:${p2(d.getMinutes())}:${p2(d.getSeconds())}.${p2(d.getMilliseconds(), 3)}`
    const now = Date.now()
    if (now >= dayEnd || now < dayStart) {
      const s = new Date(now)
      s.setHours(0, 0, 0, 0)
      dayStart = s.getTime()
      s.setDate(s.getDate() + 1)
      dayEnd = s.getTime()
    }
    if (ms >= dayStart && ms < dayEnd) return t
    return `${p2(d.getMonth() + 1)}-${p2(d.getDate())} ${t}`
  }

  const CCOLORS = ['#78aeff', '#c49cff', '#5fd0c4', '#f0b440', '#f29ec4', '#9fd46b']
  function ccolor(name: string): string {
    let h = 0
    for (const ch of name) h = (h * 31 + ch.charCodeAt(0)) >>> 0
    return CCOLORS[h % CCOLORS.length]
  }

  // Each pod gets the next color when its first line arrives, so that the
  // pods of one workload have different colors.
  const podColors = new Map<string, string>()
  function pcolor(pod: string): string {
    let c = podColors.get(pod)
    if (!c) podColors.set(pod, (c = CCOLORS[podColors.size % CCOLORS.length]))
    return c
  }

  function sizeText(n: number): string {
    return n >= 1000 * 1024 ? `${(n / 1048576).toFixed(1)} MB` : `${Math.max(1, Math.round(n / 1024))} KB`
  }

  async function save() {
    const text = filtered
      .filter((r) => r.format !== 'note')
      .map((r) => (r.tsText ? `${r.tsText} ` : '') + (group ? `[${r.pod}${multi ? '/' + r.container : ''}] ` : multi ? `[${r.container}] ` : '') + r.raw)
      .join('\n')
    await api.saveText(`${name}${multi ? '' : '-' + container}${previous ? '-previous' : ''}.log`, text).catch(() => {})
  }
</script>

<div class="lv-wrap">
  <div class="tools">
    <label class="sel" title={group ? 'Container. The view shows this container of all pods.' : 'Container'}>
      <Icon name="box" size={13} />
      <select bind:value={container}>
        {#each containers as c (c.name)}
          <option value={c.name}>{c.name}{c.init ? ' (init)' : ''}{c.restarts ? `  ↻${c.restarts}` : ''}</option>
        {/each}
        {#if containers.filter((c) => !c.init).length > 1}<option value="*">All containers</option>{/if}
      </select>
      <Icon name="chevron-down" size={12} />
    </label>
    {#if !group}
      <button
        class="btn ghost"
        class:on={previous}
        onclick={() => (previous = !previous)}
        title="Logs of the container instance that ran before the last restart. This shows why a container crashed.">
        <Icon name="clock" size={14} />Previous
      </button>
    {/if}
    <label class="sel" title={group ? 'Lines to load from the end of each container. With many containers, Bunting loads fewer lines from each, because the view keeps 20,000 lines.' : 'Lines to load from the end'}>
      <select bind:value={tail}>
        <option value={100}>Last 100</option>
        <option value={500}>Last 500</option>
        <option value={1000}>Last 1,000</option>
        <option value={5000}>Last 5,000</option>
        {#if !group}<option value={0}>All lines</option>{/if}
      </select>
      <Icon name="chevron-down" size={12} />
    </label>
    <span class="div"></span>
    <label class="field filt" title="Text, or /regex/">
      <Icon name="filter" size={13} />
      <input bind:value={filter} placeholder="Filter lines or /regex/" spellcheck="false" />
      {#if filter}<button class="x" onclick={() => (filter = '')}><Icon name="x" size={12} /></button>{/if}
    </label>
    <div class="seg" role="group" aria-label="Level">
      <button class:on={levelFilter === 'all'} onclick={() => (levelFilter = 'all')}>All</button>
      <button class:on={levelFilter === 'warn'} onclick={() => (levelFilter = 'warn')} title="Warnings and errors">
        Warn{#if warns + errors}<span class="n tone-warn">{(warns + errors).toLocaleString()}</span>{/if}
      </button>
      <button class:on={levelFilter === 'error'} onclick={() => (levelFilter = 'error')}>
        Error{#if errors}<span class="n tone-err">{errors.toLocaleString()}</span>{/if}
      </button>
    </div>
    <span class="sp grow"></span>
    <div class="seg" role="group" aria-label="Format">
      <button class:on={fmt === 'compact'} onclick={() => setFormat('compact')} title="One short line for each log line: the level, the message and a few fields. Click a line to see all its fields.">Compact</button>
      <button class:on={fmt === 'expanded'} onclick={() => setFormat('expanded')} title="Show all fields of each JSON, logfmt and klog line">Expanded</button>
      <button class:on={fmt === 'raw'} onclick={() => setFormat('raw')} title="The lines as the container wrote them">Raw</button>
    </div>
    <button class="icon-btn" class:on={wrap} title="Wrap long lines" onclick={() => setSetting('logWrap', !wrap)}><Icon name="wrap" size={15} /></button>
    <button class="icon-btn" class:on={showTs} title="Show timestamps (local time)" onclick={() => setSetting('logTimestamps', !showTs)}><Icon name="clock" size={15} /></button>
    <button class="icon-btn" title="Save the lines that are shown" onclick={save}><Icon name="download" size={15} /></button>
    <button class="icon-btn" title="Load again" onclick={start}><Icon name="refresh" size={15} /></button>
  </div>

  <div class="logs mono" class:wrap>
    <span class="probe" bind:this={probe} aria-hidden="true">0000000000000000000000000000000000000000</span>
    <VirtualRows bind:this={list} items={filtered} key={(r) => r.id} {estimate} tail bind:follow bind:width natural={!wrap} overscan={700} header={top} headerHeight={6} after={notes}>
      {#snippet row(r)}
        {#if r.format === 'note'}
          <div class="ll gap" class:info={r.level === 'info'}><span class="rule"></span><span class="selectable">{r.msg}</span><span class="rule"></span></div>
        {:else}
          {@const open = isOpen(r)}
          {@const can = openable(r)}
          <div class="ll lvl-{r.level}" class:open>
            <div
              class="sum"
              class:can
              role="button"
              tabindex="-1"
              aria-expanded={can ? open : undefined}
              onclick={() => {
                if (!window.getSelection()?.toString()) toggle(r)
              }}
              onkeydown={() => {}}>
              {#if showTs}<span class="t" title={r.tsText}>{fmtTime(r.ts)}</span>{/if}
              {#if group}
                <button
                  class="p"
                  style="color:{pcolor(r.pod)}"
                  title="{r.pod}. Click to open the logs of this pod."
                  onclick={(e) => {
                    e.stopPropagation()
                    app.openObject(ctx, 'pods', ns, r.pod, 'logs', r.container)
                  }}>{shortPodName(r.pod, name)}</button>
              {/if}
              {#if multi}<span class="c" style="color:{ccolor(r.container)}">{r.container}</span>{/if}
              {#if fmt === 'raw'}
                <span class="m selectable"
                  >{@html ansiToHtml(r.raw, RAW_CHARS)}{#if r.raw.length > RAW_CHARS}<span class="more">+{(r.raw.length - RAW_CHARS).toLocaleString()} chars</span>{/if}{#if r.cut}<span
                      class="more warn">cut at 1 MB</span
                    >{/if}</span>
              {:else}
                <span class="lv">{LV[r.level]}</span>
                <span class="tw">{#if can}<Icon name={open ? 'chevron-down' : 'chevron-right'} size={11} />{/if}</span>
                <span class="m selectable"
                  >{#if r.httpStatus}<span class="hs s{Math.floor(r.httpStatus / 100)}">{r.httpStatus}</span>{/if}{r.msg}{#if r.more > 0}<span class="more">+{r.more.toLocaleString()} chars</span
                    >{/if}{#each r.fields as [k, v]}<span class="f">{' '}<span class="fk">{k}</span>=<span class="fv">{v}</span></span>{/each}{#if r.rest > 0}<span class="more"
                      >+{r.rest.toLocaleString()} {r.rest === 1 ? 'field' : 'fields'}</span
                    >{:else if r.rest < 0}<span class="more">JSON, {sizeText(r.raw.length)}</span>{/if}{#if r.cut}<span class="more warn">cut at 1 MB</span>{/if}</span>
              {/if}
            </div>
            {#if open}<LogDetail {r} tree={treeOf(r)} onfilter={filterBy} onask={insights.aiOn(ctx) ? () => ask(r) : undefined} />{/if}
          </div>
        {/if}
      {/snippet}
    </VirtualRows>
  </div>

  {#snippet top()}<div class="topgap"></div>{/snippet}

  {#snippet notes()}
    {#if status === 'connecting'}
      <div class="note"><span class="spinner"></span> Connecting to the log stream</div>
    {:else if status === 'error' || (message && !records.length)}
      <div class="note err">
        <Icon name="alert" size={14} />
        <span class="selectable">{message || 'The log stream failed.'}</span>
      </div>
    {:else if group && !records.length && status === 'streaming'}
      <div class="note">{sourceCount ? 'No log lines.' : 'No pod has a container that started. When a pod starts, its lines show here.'}</div>
    {:else if !records.length && (status === 'done' || ended.length)}
      <div class="note">No log lines{previous ? ' from the previous instance' : ''}.</div>
    {:else if records.length && !filtered.length}
      <div class="note">No lines match the filter.</div>
    {/if}
    {#if ended.length && !previous && records.length}
      <div class="end">
        <span>The stream ended{ended.length > 1 || multi ? ` for ${ended.join(', ')}` : ''}. The container probably stopped.</span>
        <button class="linkish" onclick={start}>Reconnect</button>
        {#if restarted}<button class="linkish" onclick={() => (previous = true)}>Show previous logs</button>{/if}
      </div>
    {/if}
    <div class="endgap"></div>
  {/snippet}

  <div class="foot">
    <span class="st">
      {#if group && status === 'streaming'}<span class="dot {podCount ? 'ok' : 'hollow'}"></span> {streamText}
      {:else if status === 'streaming' && !previous && !ended.length}<span class="dot ok"></span> Streaming
      {:else if previous}<span class="dot"></span> Previous instance
      {:else}<span class="dot hollow"></span> Not streaming{/if}
    </span>
    <span class="num">{shownCount.toLocaleString()} {shownCount === 1 ? 'line' : 'lines'}{shownCount !== lineCount ? ` of ${lineCount.toLocaleString()}` : ''}</span>
    {#if skipped}
      <span class="num skipped" title="The container wrote lines faster than Bunting can show them. The list shows where lines are not here.">{skipped.toLocaleString()} not shown</span>
    {/if}
    {#if over}
      <span class="skipped" title="Bunting follows at most {MAX_SOURCES} containers at the same time. Select one container, or open a pod, to see the others.">{over.toLocaleString()} {over === 1 ? 'container is' : 'containers are'} not shown</span>
    {/if}
    {#if lost}
      <span class="skipped" title="The connection for the log of a container that still runs stopped. Bunting tries to connect again, and the new lines show after that.">
        The log of {lost.toLocaleString()} {lost === 1 ? 'container' : 'containers'} stopped. <button class="linkish" onclick={start}>Load again</button>
      </span>
    {/if}
    {#if held}
      <span class="skipped" title="While you read older lines, no line goes away. The view is full now, and the new lines wait.">The view is full. Go to the latest lines to continue.</span>
    {/if}
    <span class="sp"></span>
    {#if !follow}
      <button class="btn primary latest" onclick={jumpLatest}>
        <Icon name="arrow-right" size={13} class="down" />{unseen + waiting ? `${(unseen + waiting).toLocaleString()} new lines` : 'Jump to latest'}
      </button>
    {/if}
  </div>
</div>

<style>
  .lv-wrap {
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
  }
  .tools {
    display: flex;
    align-items: center;
    gap: 6px;
    padding: 9px 14px 9px 20px;
    border-bottom: 1px solid var(--line-soft);
    flex-wrap: wrap;
    row-gap: 8px;
  }
  .tools > * {
    flex: none;
  }
  .sel {
    position: relative;
    display: flex;
    align-items: center;
    gap: 6px;
    height: 28px;
    padding: 0 8px;
    border: 1px solid var(--line);
    border-radius: var(--r-md);
    background: var(--surface);
    color: var(--text-2);
  }
  .sel select {
    appearance: none;
    -webkit-appearance: none;
    border: 0;
    background: none;
    color: var(--text);
    padding-right: 2px;
    outline: none;
    max-width: 220px;
  }
  .div {
    width: 1px;
    height: 18px;
    background: var(--line);
    margin: 0 4px;
  }
  .tools > .filt {
    flex: 1 1 150px;
    min-width: 120px;
    max-width: 300px;
  }
  .x {
    display: grid;
    place-items: center;
    color: var(--text-3);
  }
  .seg {
    display: inline-flex;
    padding: 2px;
    border-radius: var(--r-md);
    background: var(--surface);
    border: 1px solid var(--line);
  }
  .seg button {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 22px;
    padding: 0 8px;
    border-radius: 5px;
    color: var(--text-2);
    font-size: var(--fs-sm);
    font-weight: 500;
  }
  .seg button.on {
    background: var(--surface-3);
    color: var(--text);
  }
  .n {
    font-size: var(--fs-xs);
  }
  .sp {
    flex: 1;
  }
  .tools > .sp.grow {
    flex: 1 1 0;
  }
  .logs {
    position: relative;
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
    font-size: 12px;
    line-height: 1.55;
    background: var(--bg);
  }
  .probe {
    position: absolute;
    visibility: hidden;
    white-space: pre;
    pointer-events: none;
  }
  .topgap {
    height: 6px;
  }
  .endgap {
    height: 16px;
  }
  .ll {
    padding: 1px 20px;
    border-left: 2px solid transparent;
  }
  .sum {
    display: flex;
    gap: 10px;
    white-space: pre;
  }
  .sum.can {
    cursor: pointer;
  }
  .wrap .sum {
    white-space: pre-wrap;
  }
  .wrap .m {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .sum:hover {
    background: var(--hover);
  }
  .ll.lvl-error,
  .ll.lvl-fatal {
    border-left-color: var(--err);
    background: color-mix(in srgb, var(--err-bg) 55%, transparent);
  }
  .ll.lvl-warn {
    border-left-color: var(--warn);
  }
  .ll.gap {
    display: flex;
    align-items: center;
    gap: 12px;
    padding-top: 5px;
    padding-bottom: 5px;
    color: var(--warn);
    font-family: var(--font-ui);
    font-size: var(--fs-sm);
    white-space: nowrap;
  }
  .ll.gap.info {
    color: var(--text-3);
  }
  .rule {
    flex: 1;
    min-width: 24px;
    height: 1px;
    background: var(--line);
  }
  .tw {
    flex: none;
    width: 11px;
    margin: 0 -4px;
    color: var(--text-3);
    display: inline-flex;
    align-items: center;
    height: 18.6px;
  }
  .more {
    margin-left: 8px;
    padding: 0 6px;
    border-radius: 8px;
    background: var(--surface-2);
    color: var(--text-2);
    font-family: var(--font-ui);
    font-size: 10.5px;
    line-height: 16px;
    display: inline-block;
    vertical-align: 1px;
    white-space: nowrap;
    user-select: none;
    -webkit-user-select: none;
    cursor: pointer;
  }
  .more.warn {
    background: var(--warn-bg);
    color: var(--warn);
  }
  .skipped {
    color: var(--warn);
  }
  .t {
    flex: none;
    color: var(--text-3);
    user-select: none;
    -webkit-user-select: none;
  }
  .c {
    flex: none;
    max-width: 16ch;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .p {
    flex: none;
    align-self: flex-start;
    font: inherit;
    line-height: inherit;
    white-space: pre;
    cursor: pointer;
  }
  .p:hover {
    text-decoration: underline;
  }
  .lv {
    flex: none;
    width: 3ch;
    font-weight: 600;
    color: var(--text-3);
  }
  .lvl-error .lv,
  .lvl-fatal .lv {
    color: var(--err);
  }
  .lvl-warn .lv {
    color: var(--warn);
  }
  .lvl-info .lv {
    color: var(--accent);
  }
  .lvl-debug .lv,
  .lvl-trace .lv {
    color: var(--text-3);
  }
  .lvl-debug .m,
  .lvl-trace .m {
    color: var(--text-2);
  }
  .m {
    color: var(--text);
  }
  .f {
    color: var(--text-3);
    margin-left: 0.6ch;
  }
  .fk {
    color: var(--text-3);
  }
  .fv {
    color: var(--text-2);
  }
  .hs {
    display: inline-block;
    margin-right: 8px;
    padding: 0 4px;
    border-radius: 3px;
    font-weight: 600;
  }
  .hs.s2 {
    color: var(--ok);
    background: var(--ok-bg);
  }
  .hs.s3 {
    color: var(--accent);
    background: var(--selected);
  }
  .hs.s4 {
    color: var(--warn);
    background: var(--warn-bg);
  }
  .hs.s5 {
    color: var(--err);
    background: var(--err-bg);
  }
  .note {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 18px 20px;
    color: var(--text-2);
    font-family: var(--font-ui);
    font-size: var(--fs-md);
  }
  .note.err {
    color: var(--err);
  }
  .end {
    display: flex;
    gap: 14px;
    margin: 10px 20px 0;
    padding: 8px 12px;
    border-radius: 6px;
    background: var(--surface);
    color: var(--text-2);
    font-family: var(--font-ui);
    font-size: var(--fs-sm);
  }
  .foot {
    display: flex;
    align-items: center;
    gap: 16px;
    height: 34px;
    padding: 0 14px 0 20px;
    border-top: 1px solid var(--line-soft);
    color: var(--text-3);
    font-size: var(--fs-sm);
    flex: none;
  }
  .st {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }
  .latest {
    height: 24px;
    font-size: var(--fs-sm);
  }
  .latest :global(.down) {
    transform: rotate(90deg);
  }
</style>
