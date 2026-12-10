<script lang="ts">
  import { onDestroy, untrack } from 'svelte'
  import { SvelteMap } from 'svelte/reactivity'
  import Icon from './Icon.svelte'
  import LogDetail from './LogDetail.svelte'
  import VirtualRows from './VirtualRows.svelte'
  import { api, errText, events } from '../lib/api'
  import { TreeState } from '../lib/jsontree.svelte'
  import { LogFilter, compileFilter } from '../lib/logfilter'
  import { ansiToHtml, canOpen, noteLine, parseLine, type Level, type LogRecord } from '../lib/logparse'
  import { app } from '../lib/state.svelte'
  import type { LogEvent, LogFormat } from '../lib/types'

  let { ctx, pod, initial, initialPrevious }: { ctx: string; pod: any; initial?: string; initialPrevious?: boolean } = $props()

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

  const ns: string = untrack(() => pod.metadata.namespace)
  const podName: string = untrack(() => pod.metadata.name)

  interface C {
    name: string
    init: boolean
    restarts: number
  }
  let containers = $derived.by((): C[] => {
    const st = new Map<string, any>()
    for (const s of [...(pod.status?.initContainerStatuses ?? []), ...(pod.status?.containerStatuses ?? []), ...(pod.status?.ephemeralContainerStatuses ?? [])])
      st.set(s.name, s)
    return [
      ...(pod.spec?.initContainers ?? []).map((c: any) => ({ name: c.name, init: true, restarts: st.get(c.name)?.restartCount ?? 0 })),
      ...(pod.spec?.containers ?? []).map((c: any) => ({ name: c.name, init: false, restarts: st.get(c.name)?.restartCount ?? 0 })),
      ...(pod.spec?.ephemeralContainers ?? []).map((c: any) => ({ name: c.name, init: false, restarts: 0 })),
    ]
  })

  const firstMain = untrack(() => (pod.spec?.containers ?? [])[0]?.name ?? '')
  let container = $state<string>(untrack(() => initial) ?? firstMain)
  let previous = $state(untrack(() => !!initialPrevious))
  let tail = $state(app.settings.logTail)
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

  // ---- New lines ----
  //
  // The lines of the stream go into a queue. One time for each frame, the
  // view reads lines from the queue for a short time and shows them. Thus a
  // fast stream cannot stop the window: the queue gets longer, and when it
  // has more lines than the view can keep, the oldest lines in it are
  // dropped before any work is done on them.
  type Item = { c: string; t: string; cut?: boolean } | { skipped: number } | { ended: string; error?: string } | { completed: true }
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
    let n = 0
    while (head < queue.length) {
      const it = queue[head++]
      if ('t' in it) {
        queuedLines--
        queuedChars -= it.t.length
        add.push(parseLine(it.c, it.t, it.cut))
        if ((++n & 15) === 0 && performance.now() - t0 > PARSE_MS) break
      } else if ('skipped' in it) {
        skipped += it.skipped
        add.push(noteLine(gapText(it.skipped)))
      } else if ('ended' in it) {
        ended = [...ended, it.ended]
        if (it.error) message = it.error
      } else completed = true
    }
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
    if (e.ended) queue.push({ ended: e.ended, error: e.error })
    if (e.completed) queue.push({ completed: true })
    schedule()
  }

  function stop() {
    off?.()
    off = null
    if (streamId) api.stopLogs(streamId).catch(() => {})
    streamId = null
    unschedule()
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
    const names = container === '*' ? containers.filter((c) => !c.init).map((c) => c.name) : [container]
    try {
      const id = await api.startLogs({
        context: ctx,
        namespace: ns,
        pod: podName,
        containers: names,
        previous,
        tailLines: tail,
        follow: !previous,
      })
      if (gen !== generation) {
        api.stopLogs(id)
        events.drop(id)
        return
      }
      streamId = id
      status = 'streaming'
      off = events.onLogs(id, onEvent)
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

  function sizeText(n: number): string {
    return n >= 1000 * 1024 ? `${(n / 1048576).toFixed(1)} MB` : `${Math.max(1, Math.round(n / 1024))} KB`
  }

  async function save() {
    const text = filtered
      .filter((r) => r.format !== 'note')
      .map((r) => (r.tsText ? `${r.tsText} ` : '') + (multi ? `[${r.container}] ` : '') + r.raw)
      .join('\n')
    await api.saveText(`${podName}${multi ? '' : '-' + container}${previous ? '-previous' : ''}.log`, text).catch(() => {})
  }
</script>

<div class="lv-wrap">
  <div class="tools">
    <label class="sel" title="Container">
      <Icon name="box" size={13} />
      <select bind:value={container}>
        {#each containers as c (c.name)}
          <option value={c.name}>{c.name}{c.init ? ' (init)' : ''}{c.restarts ? `  ↻${c.restarts}` : ''}</option>
        {/each}
        {#if containers.filter((c) => !c.init).length > 1}<option value="*">All containers</option>{/if}
      </select>
      <Icon name="chevron-down" size={12} />
    </label>
    <button
      class="btn ghost"
      class:on={previous}
      onclick={() => (previous = !previous)}
      title="Logs of the container instance that ran before the last restart. This shows why a container crashed.">
      <Icon name="clock" size={14} />Previous
    </button>
    <label class="sel" title="Lines to load from the end">
      <select bind:value={tail}>
        <option value={100}>Last 100</option>
        <option value={500}>Last 500</option>
        <option value={1000}>Last 1,000</option>
        <option value={5000}>Last 5,000</option>
        <option value={0}>All lines</option>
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
          <div class="ll gap"><span class="rule"></span><span>{r.msg}</span><span class="rule"></span></div>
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
            {#if open}<LogDetail {r} tree={treeOf(r)} onfilter={filterBy} />{/if}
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
      {#if status === 'streaming' && !previous && !ended.length}<span class="dot ok"></span> Streaming
      {:else if previous}<span class="dot"></span> Previous instance
      {:else}<span class="dot hollow"></span> Not streaming{/if}
    </span>
    <span class="num">{shownCount.toLocaleString()} {shownCount === 1 ? 'line' : 'lines'}{shownCount !== lineCount ? ` of ${lineCount.toLocaleString()}` : ''}</span>
    {#if skipped}
      <span class="num skipped" title="The container wrote lines faster than Bunting can show them. The list shows where lines are not here.">{skipped.toLocaleString()} not shown</span>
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
