<script lang="ts">
  import { onDestroy, tick } from 'svelte'
  import Icon from './Icon.svelte'
  import { api, errText, events } from '../lib/api'
  import { ansiToHtml, parseLine, type Level, type LogRecord } from '../lib/logparse'
  import { app } from '../lib/state.svelte'
  import type { LogEvent } from '../lib/types'

  let { ctx, pod, initial, initialPrevious }: { ctx: string; pod: any; initial?: string; initialPrevious?: boolean } = $props()

  const MAX_LINES = 20000
  const ns: string = pod.metadata.namespace
  const podName: string = pod.metadata.name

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

  const firstMain = (pod.spec?.containers ?? [])[0]?.name ?? ''
  let container = $state<string>(initial ?? firstMain)
  let previous = $state(!!initialPrevious)
  let tail = $state(app.settings.logTail)
  let mode = $state<'formatted' | 'raw'>('formatted')
  let filter = $state('')
  let levelFilter = $state<'all' | 'warn' | 'error'>('all')
  let records = $state.raw<LogRecord[]>([])
  let status = $state<'connecting' | 'streaming' | 'done' | 'error'>('connecting')
  let message = $state('')
  let ended = $state<string[]>([])
  let stick = $state(true)
  let unseen = $state(0)
  let renderLimit = $state(3000)
  let expanded = $state(new Set<number>())
  let scroller: HTMLDivElement | undefined = $state()
  let generation = 0

  let wrap = $derived(app.settings.logWrap)
  let showTs = $derived(app.settings.logTimestamps)
  let multi = $derived(container === '*')
  let restarted = $derived(containers.find((c) => c.name === container)?.restarts ?? 0)

  let streamId: string | null = null
  let off: (() => void) | null = null

  function stop() {
    off?.()
    off = null
    if (streamId) api.stopLogs(streamId).catch(() => {})
    streamId = null
  }

  async function start() {
    stop()
    const gen = ++generation
    records = []
    ended = []
    expanded = new Set()
    unseen = 0
    stick = true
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

  function onEvent(e: LogEvent) {
    if (e.lines?.length) {
      const add = e.lines.map((l) => parseLine(l.c, l.t))
      let next = records.length + add.length > MAX_LINES ? records.slice(records.length + add.length - MAX_LINES) : records.slice()
      next.push(...add)
      records = next
      if (!stick) unseen += add.length
      else scrollDown()
    }
    if (e.ended) {
      ended = [...ended, e.ended]
      if (e.error) message = e.error
    }
    if (e.completed) {
      status = message && !records.length ? 'error' : 'done'
    }
  }

  async function scrollDown() {
    await tick()
    if (scroller && stick) scroller.scrollTop = scroller.scrollHeight
  }

  function onScroll() {
    if (!scroller) return
    const atBottom = scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight < 32
    if (atBottom && !stick) {
      stick = true
      unseen = 0
    } else if (!atBottom && stick) stick = false
  }

  function jumpLatest() {
    stick = true
    unseen = 0
    scrollDown()
  }

  $effect(() => {
    container
    previous
    tail
    start()
  })
  onDestroy(stop)

  const LEVEL_RANK: Record<string, number> = { fatal: 5, error: 4, warn: 3, info: 2, debug: 1, trace: 0, '': 2 }
  let filtered = $derived.by(() => {
    const min = levelFilter === 'error' ? 4 : levelFilter === 'warn' ? 3 : -1
    let re: RegExp | null = null
    let t = filter.trim()
    if (t.startsWith('/') && t.endsWith('/') && t.length > 2) {
      try {
        re = new RegExp(t.slice(1, -1), 'i')
      } catch {
        re = null
      }
    }
    const tl = t.toLowerCase()
    if (min < 0 && !t) return records
    return records.filter((r) => {
      if (min >= 0 && LEVEL_RANK[r.level] < min) return false
      if (!t) return true
      if (re) return re.test(r.raw)
      return r.lower.includes(tl) || r.raw.toLowerCase().includes(tl)
    })
  })
  let shown = $derived(filtered.length > renderLimit ? filtered.slice(filtered.length - renderLimit) : filtered)
  let hidden = $derived(filtered.length - shown.length)

  let counts = $derived.by(() => {
    let e = 0
    let w = 0
    for (const r of records) {
      if (r.level === 'error' || r.level === 'fatal') e++
      else if (r.level === 'warn') w++
    }
    return { e, w }
  })

  const LV: Record<Level, string> = { fatal: 'FTL', error: 'ERR', warn: 'WRN', info: 'INF', debug: 'DBG', trace: 'TRC', '': '' }

  function fmtTime(ms: number): string {
    if (!ms) return ''
    const d = new Date(ms)
    const p = (n: number, l = 2) => String(n).padStart(l, '0')
    const t = `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}.${p(d.getMilliseconds(), 3)}`
    const today = new Date()
    if (d.toDateString() === today.toDateString()) return t
    return `${p(d.getMonth() + 1)}-${p(d.getDate())} ${t}`
  }

  const CCOLORS = ['#78aeff', '#c49cff', '#5fd0c4', '#f0b440', '#f29ec4', '#9fd46b']
  function ccolor(name: string): string {
    let h = 0
    for (const ch of name) h = (h * 31 + ch.charCodeAt(0)) >>> 0
    return CCOLORS[h % CCOLORS.length]
  }

  function toggleExpand(id: number) {
    const s = new Set(expanded)
    if (s.has(id)) s.delete(id)
    else s.add(id)
    expanded = s
  }

  function setSetting(k: 'logWrap' | 'logTimestamps', v: boolean) {
    app.settings[k] = v
    app.saveSettings()
  }

  async function save() {
    const text = filtered.map((r) => (r.tsText ? `${r.tsText} ` : '') + (multi ? `[${r.container}] ` : '') + r.raw).join('\n')
    await api.saveText(`${podName}${multi ? '' : '-' + container}${previous ? '-previous' : ''}.log`, text).catch(() => {})
  }

  function pretty(r: LogRecord): string {
    if (r.json) return JSON.stringify(r.json, null, 2)
    return r.raw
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
        Warn{#if counts.w + counts.e}<span class="n tone-warn">{counts.w + counts.e}</span>{/if}
      </button>
      <button class:on={levelFilter === 'error'} onclick={() => (levelFilter = 'error')}>
        Error{#if counts.e}<span class="n tone-err">{counts.e}</span>{/if}
      </button>
    </div>
    <span class="sp grow"></span>
    <div class="seg" role="group" aria-label="Format">
      <button class:on={mode === 'formatted'} onclick={() => (mode = 'formatted')} title="Parse JSON, logfmt and klog lines">Formatted</button>
      <button class:on={mode === 'raw'} onclick={() => (mode = 'raw')}>Raw</button>
    </div>
    <button class="icon-btn" class:on={wrap} title="Wrap long lines" onclick={() => setSetting('logWrap', !wrap)}><Icon name="wrap" size={15} /></button>
    <button class="icon-btn" class:on={showTs} title="Show timestamps (local time)" onclick={() => setSetting('logTimestamps', !showTs)}><Icon name="clock" size={15} /></button>
    <button class="icon-btn" title="Save the lines that are shown" onclick={save}><Icon name="download" size={15} /></button>
    <button class="icon-btn" title="Load again" onclick={start}><Icon name="refresh" size={15} /></button>
  </div>

  <div class="logs mono" class:wrap bind:this={scroller} onscroll={onScroll}>
    {#if hidden > 0}
      <button class="more" onclick={() => (renderLimit += 3000)}>Show {Math.min(hidden, 3000).toLocaleString()} earlier lines ({hidden.toLocaleString()} hidden)</button>
    {/if}
    {#each shown as r (r.id)}
      <div
        class="ll lvl-{r.level}"
        class:exp={expanded.has(r.id)}
        role="button"
        tabindex="-1"
        onclick={(e) => {
          if (window.getSelection()?.toString()) return
          if (mode === 'formatted' && (r.fields.length || r.json)) toggleExpand(r.id)
        }}
        onkeydown={() => {}}>
        {#if showTs}<span class="t" title={r.tsText}>{fmtTime(r.ts)}</span>{/if}
        {#if multi}<span class="c" style="color:{ccolor(r.container)}">{r.container}</span>{/if}
        {#if mode === 'raw'}
          <span class="m selectable">{@html ansiToHtml(r.raw)}</span>
        {:else}
          <span class="lv">{LV[r.level]}</span>
          <span class="m selectable">
            {#if r.httpStatus}<span class="hs s{Math.floor(r.httpStatus / 100)}">{r.httpStatus}</span>{/if}{r.msg}{#each r.fields as [k, v] (k)}<span class="f">{' '}<span class="fk">{k}</span>=<span class="fv">{v}</span></span>{/each}
          </span>
          {#if expanded.has(r.id)}
            <pre class="pretty selectable">{pretty(r)}</pre>
          {/if}
        {/if}
      </div>
    {/each}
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
  </div>

  <div class="foot">
    <span class="st">
      {#if status === 'streaming' && !previous && !ended.length}<span class="dot ok"></span> Streaming
      {:else if previous}<span class="dot"></span> Previous instance
      {:else}<span class="dot hollow"></span> Not streaming{/if}
    </span>
    <span class="num">{filtered.length.toLocaleString()} {filtered.length === 1 ? 'line' : 'lines'}{filtered.length !== records.length ? ` of ${records.length.toLocaleString()}` : ''}</span>
    <span class="sp"></span>
    {#if !stick}
      <button class="btn primary latest" onclick={jumpLatest}>
        <Icon name="arrow-right" size={13} class="down" />{unseen ? `${unseen.toLocaleString()} new lines` : 'Jump to latest'}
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
  .rc {
    padding: 0 5px;
    border-radius: 8px;
    background: var(--warn-bg);
    color: var(--warn);
    font-size: var(--fs-xs);
    line-height: 16px;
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
    flex: 1;
    min-height: 0;
    overflow: auto;
    padding: 6px 0 16px;
    font-size: 12px;
    line-height: 1.55;
    background: var(--bg);
  }
  .ll {
    display: flex;
    gap: 10px;
    padding: 1px 20px;
    white-space: pre;
    min-width: max-content;
    content-visibility: auto;
    contain-intrinsic-size: auto 19px;
    border-left: 2px solid transparent;
  }
  .wrap .ll {
    white-space: pre-wrap;
    min-width: 0;
    flex-wrap: wrap;
  }
  .wrap .m {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .ll:hover {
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
  .pretty {
    flex-basis: 100%;
    margin: 4px 0 6px;
    padding: 8px 10px;
    border-radius: 6px;
    background: var(--surface);
    border: 1px solid var(--line-soft);
    white-space: pre-wrap;
    color: var(--text);
    font: inherit;
  }
  .more {
    display: block;
    margin: 4px 20px 8px;
    color: var(--accent);
    font-family: var(--font-ui);
    font-size: var(--fs-sm);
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
