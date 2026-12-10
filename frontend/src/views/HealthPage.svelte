<script lang="ts">
  import { onDestroy } from 'svelte'
  import Icon from '../components/Icon.svelte'
  import Flag from '../components/Flag.svelte'
  import NamespacePicker from '../components/NamespacePicker.svelte'
  import { acquire, release, type LiveTable } from '../lib/livetable.svelte'
  import { cellText, duration, plural } from '../lib/format'
  import { toneFor } from '../lib/status'
  import { app } from '../lib/state.svelte'
  import type { ClusterInfo, ClusterRoute, Row } from '../lib/types'

  let { route, info }: { route: ClusterRoute; info: ClusterInfo } = $props()

  const ctx = route.ctx
  let ns = $derived(app.namespace(ctx))
  const has = (k: string) => info.kinds.some((x) => x.key === k)

  const nodes = acquire({ context: ctx, key: 'nodes' })
  let pods = $state<LiveTable | null>(null)
  let deps = $state<LiveTable | null>(null)
  let sts = $state<LiveTable | null>(null)
  let ds = $state<LiveTable | null>(null)
  let evs = $state<LiveTable | null>(null)

  $effect(() => {
    const n = ns
    const t = [
      (pods = acquire({ context: ctx, key: 'pods', namespace: n })),
      (deps = has('deployments.apps') ? acquire({ context: ctx, key: 'deployments.apps', namespace: n }) : null),
      (sts = has('statefulsets.apps') ? acquire({ context: ctx, key: 'statefulsets.apps', namespace: n }) : null),
      (ds = has('daemonsets.apps') ? acquire({ context: ctx, key: 'daemonsets.apps', namespace: n }) : null),
      // Only warnings: the server filters, so normal events do not come here.
      (evs = acquire({ context: ctx, key: 'events', namespace: n, fieldSelector: 'type=Warning', includeObject: true })),
    ]
    return () => t.forEach((x) => x && release(x))
  })
  onDestroy(() => release(nodes))

  // The lists that stopped at the limit of 20,000 objects. The numbers
  // from these lists are too small, and the page says so.
  let cut = $derived([pods?.truncated ? 'pods' : '', deps?.truncated ? 'deployments' : '', evs?.truncated ? 'warning events' : ''].filter(Boolean))

  function col(t: LiveTable, name: string): number {
    return t.columns.findIndex((c) => c.name.toLowerCase() === name)
  }

  interface Stat {
    total: number
    ok: number
    warn: number
    err: number
    loaded: boolean
    error: string
  }

  // A card shows numbers only when the list is complete. A long list arrives
  // page by page, and a count of the first pages would look like a total.
  function readyStat(t: LiveTable | null, column = 'ready'): Stat {
    const s: Stat = { total: 0, ok: 0, warn: 0, err: 0, loaded: !!t?.complete, error: t?.status === 'error' ? t.error : '' }
    if (!t) return s
    const i = col(t, column)
    for (const r of t.rows) {
      s.total++
      const tone = i >= 0 ? toneFor(column, r.cells[i]) : 'ok'
      if (tone === 'err') s.err++
      else if (tone === 'warn') s.warn++
      else s.ok++
    }
    return s
  }

  type PodTone = 'ok' | 'warn' | 'err'
  // The tone of a pod row. A row object does not change, so each row is
  // classified one time, not again for each update of the list.
  const podTones = new WeakMap<Row, PodTone>()
  let podCols = $derived(pods ? { status: col(pods, 'status'), ready: col(pods, 'ready'), restarts: col(pods, 'restarts') } : null)

  function podTone(r: Row, si: number, ri: number): PodTone {
    let tone = podTones.get(r)
    if (tone) return tone
    const status = cellText(r.cells[si])
    const st = toneFor('status', status)
    if (st === 'err') tone = 'err'
    else if (/^(completed|succeeded)$/i.test(status)) tone = 'ok'
    else {
      const rt = ri >= 0 ? toneFor('ready', r.cells[ri]) : 'ok'
      if (st === 'warn' || rt !== 'ok' || r.deleting) tone = rt === 'err' && status !== 'Running' ? 'err' : 'warn'
      else tone = 'ok'
    }
    podTones.set(r, tone)
    return tone
  }

  let nodeStat = $derived(readyStat(nodes, 'status'))
  let depStat = $derived(readyStat(deps))
  let stsStat = $derived(readyStat(sts))
  let dsStat = $derived.by(() => {
    const s: Stat = { total: 0, ok: 0, warn: 0, err: 0, loaded: !!ds?.complete, error: '' }
    if (!ds) return s
    const d = col(ds, 'desired')
    const r = col(ds, 'ready')
    for (const row of ds.rows) {
      s.total++
      const a = +cellText(row.cells[r])
      const b = +cellText(row.cells[d])
      if (a === b) s.ok++
      else if (a === 0) s.err++
      else s.warn++
    }
    return s
  })

  // One pass over the pods gives the counts and the pods with a problem.
  let podHealth = $derived.by(() => {
    const stat: Stat = { total: 0, ok: 0, warn: 0, err: 0, loaded: !!pods?.complete, error: pods?.status === 'error' ? pods.error : '' }
    const bad: Row[] = []
    if (!pods || !podCols) return { stat, bad }
    const { status, ready } = podCols
    for (const r of pods.rows) {
      const tone = podTone(r, status, ready)
      stat.total++
      stat[tone]++
      if (tone !== 'ok') bad.push(r)
    }
    return { stat, bad }
  })
  let podStat = $derived(podHealth.stat)

  // The 50 pods to show: failing pods first, then by name. A broken cluster
  // can have thousands of pods with a problem, so this keeps the best 50
  // and does not sort them all.
  const TOP = 50
  let problemPods = $derived.by(() => {
    if (!podCols) return []
    const { status, ready, restarts } = podCols
    const before = (a: Row, b: Row) => {
      const ta = podTone(a, status, ready)
      const tb = podTone(b, status, ready)
      return ta === tb ? a.name < b.name : ta === 'err'
    }
    const top: Row[] = []
    for (const r of podHealth.bad) {
      if (top.length === TOP && !before(r, top[TOP - 1])) continue
      let i = top.length
      while (i > 0 && before(r, top[i - 1])) i--
      top.splice(i, 0, r)
      if (top.length > TOP) top.pop()
    }
    return top.map((r) => ({ r, tone: podTone(r, status, ready), status: cellText(r.cells[status]), restarts: cellText(r.cells[restarts]) }))
  })

  // Warnings of the last hour, one line per object and reason. The parts
  // of an event that this needs are read one time for each row object.
  interface Warn {
    key: string
    last: number
    count: number
  }
  const warnInfo = new WeakMap<Row, Warn | null>()
  function warnOf(r: Row): Warn | null {
    let w = warnInfo.get(r)
    if (w === undefined) {
      const o = r.object
      if (!o || o.type !== 'Warning') w = null
      else {
        const io = o.involvedObject ?? {}
        w = {
          key: `${io.kind}/${io.namespace}/${io.name}/${o.reason}`,
          last: Date.parse(o.series?.lastObservedTime || o.lastTimestamp || o.eventTime || r.created),
          count: o.series?.count || o.count || 1,
        }
      }
      warnInfo.set(r, w)
    }
    return w
  }
  // The window of one hour moves in steps of ten seconds. A step for each
  // second would make this list work again each second for nothing.
  let hourAgo = $derived(Math.floor(app.now / 10_000) * 10_000 - 3600_000)

  let warnings = $derived.by(() => {
    if (!evs) return []
    const hour = hourAgo
    const groups = new Map<string, { o: any; reason: string; message: string; count: number; last: number; ns: string }>()
    for (const r of evs.rows) {
      const w = warnOf(r)
      if (!w || w.last < hour) continue
      const g = groups.get(w.key)
      if (!g) {
        const o = r.object
        groups.set(w.key, { o: o.involvedObject ?? {}, reason: o.reason, message: o.message, count: w.count, last: w.last, ns: r.namespace })
      } else {
        g.count += w.count
        if (w.last > g.last) {
          g.last = w.last
          g.message = r.object.message
        }
      }
    }
    return [...groups.values()].sort((a, b) => b.last - a.last).slice(0, 30)
  })

  function openRef(o: any) {
    const k = app.kindFor(ctx, o.apiVersion ?? 'v1', o.kind)
    if (k) app.openObject(ctx, k.key, o.namespace ?? '', o.name)
  }

  let cards = $derived(
    [
      { title: 'Nodes', key: 'nodes', stat: nodeStat, word: 'ready' },
      { title: 'Pods', key: 'pods', stat: podStat, word: 'healthy' },
      { title: 'Deployments', key: 'deployments.apps', stat: depStat, word: 'ready', show: !!deps },
      { title: 'StatefulSets', key: 'statefulsets.apps', stat: stsStat, word: 'ready', show: !!sts && stsStat.total > 0 },
      { title: 'DaemonSets', key: 'daemonsets.apps', stat: dsStat, word: 'ready', show: !!ds && dsStat.total > 0 },
    ].filter((c) => c.show !== false),
  )
</script>

<div class="page">
  <header class="bar drag">
    <div class="title">
      <h1>Health</h1>
      <span class="sub">{ns ? `Namespace ${ns}` : 'All namespaces'}</span>
    </div>
    <div class="tools no-drag"><NamespacePicker {ctx} /></div>
  </header>

  <div class="scroll">
    <section class="hero">
      <Flag spec={app.flag(ctx)} size={40} production={app.isProduction(ctx)} />
      <div>
        <h2>{app.displayName(ctx)}</h2>
        <p>Kubernetes {info.version}{nodeStat.loaded ? `, ${plural(nodeStat.total, 'node')}` : ''}</p>
      </div>
    </section>

    {#if cut.length}
      <p class="cut">
        This cluster has more than 20,000 {cut.length > 1 ? `${cut.slice(0, -1).join(', ')} and ${cut[cut.length - 1]}` : cut[0]}. The numbers on this page come from the first 20,000 only, so they are too small. Pick a namespace
        to get exact numbers.
      </p>
    {/if}

    <section class="cards">
      {#each cards as c (c.key)}
        {@const s = c.stat}
        <button class="card" onclick={() => app.openList(ctx, c.key)}>
          <div class="c-head"><span>{c.title}</span><Icon name="chevron-right" size={14} /></div>
          {#if !s.loaded}
            <div class="big"><span class="spinner"></span></div>
          {:else if s.error}
            <div class="c-err">{s.error}</div>
          {:else}
            <div class="big num"><strong>{s.ok}</strong><span class="of">/ {s.total}</span><span class="word">{c.word}</span></div>
            <div class="bar-seg" aria-hidden="true">
              {#if s.total === 0}<span class="none"></span>{/if}
              {#if s.ok}<span class="ok" style="flex:{s.ok}"></span>{/if}
              {#if s.warn}<span class="warn" style="flex:{s.warn}"></span>{/if}
              {#if s.err}<span class="err" style="flex:{s.err}"></span>{/if}
            </div>
            <div class="c-foot">
              {#if s.total === 0}<span class="muted">None {ns ? 'in this namespace' : 'in the cluster'}</span>
              {:else if s.ok === s.total}<span class="tone-ok"><Icon name="check" size={13} /> All {s.total} {c.word}</span>
              {:else}
                {#if s.err}<span class="tone-err">{s.err} failing</span>{/if}
                {#if s.warn}<span class="tone-warn">{s.warn} not ready</span>{/if}
              {/if}
            </div>
          {/if}
        </button>
      {/each}
    </section>

    <div class="cols">
      <section class="panel">
        <div class="p-head">
          <h3>Pods that need attention</h3>
          {#if problemPods.length}<span class="pill err">{problemPods.length}</span>{/if}
        </div>
        {#if !pods?.loaded}
          <div class="p-empty"><span class="spinner"></span></div>
        {:else if problemPods.length === 0}
          <div class="p-empty ok"><Icon name="check" size={15} /> All pods run or completed normally.</div>
        {:else}
          {#each problemPods as p (p.r.uid)}
            <button class="line" onclick={() => app.openObject(ctx, 'pods', p.r.namespace, p.r.name)}>
              <span class="dot {p.tone}"></span>
              <span class="l-main">
                <span class="l-name">{p.r.name}</span>
                <span class="l-sub">{p.r.namespace}</span>
              </span>
              <span class="l-status tone-{p.tone}">{p.status}</span>
              <span class="l-meta num" title="Restarts">{p.restarts.split(' ')[0]} restarts</span>
            </button>
          {/each}
        {/if}
      </section>

      <section class="panel">
        <div class="p-head">
          <h3>Warnings in the last hour</h3>
          {#if warnings.length}<span class="pill warn">{warnings.length}</span>{/if}
          <button class="link" onclick={() => app.openList(ctx, 'events')}>All events</button>
        </div>
        {#if !evs?.loaded}
          <div class="p-empty"><span class="spinner"></span></div>
        {:else if warnings.length === 0}
          <div class="p-empty ok"><Icon name="check" size={15} /> No warnings in the last hour.</div>
        {:else}
          {#each warnings as w (w.o.kind + w.o.namespace + w.o.name + w.reason)}
            <button class="line ev" onclick={() => openRef(w.o)}>
              <span class="w-ico tone-warn"><Icon name="alert" size={14} /></span>
              <span class="l-main">
                <span class="l-name"><span class="muted">{w.o.kind}</span> {w.o.name} <span class="tone-warn">{w.reason}</span></span>
                <span class="l-msg">{w.message}</span>
              </span>
              <span class="l-meta num">{w.count > 1 ? `×${w.count}` : ''} {duration((app.now - w.last) / 1000)} ago</span>
            </button>
          {/each}
        {/if}
      </section>
    </div>
  </div>
</div>

<style>
  .cut {
    margin: 0 0 14px;
    padding: 8px 12px;
    border-radius: var(--radius, 8px);
    background: var(--warn-bg);
    color: var(--warn);
    font-size: var(--fs-sm);
  }
  .page {
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
  }
  .bar {
    height: var(--titlebar);
    flex: none;
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 0 14px 0 20px;
  }
  .title {
    display: flex;
    align-items: baseline;
    gap: 10px;
  }
  h1 {
    margin: 0;
    font-size: var(--fs-lg);
    font-weight: 620;
  }
  .sub {
    color: var(--text-3);
    font-size: var(--fs-sm);
  }
  .scroll {
    flex: 1;
    overflow: auto;
    padding: 8px 20px 32px;
  }
  .hero {
    display: flex;
    align-items: center;
    gap: 14px;
    margin: 6px 0 20px;
  }
  h2 {
    margin: 0;
    font-size: var(--fs-xl);
    font-weight: 620;
    letter-spacing: -0.01em;
  }
  .hero p {
    margin: 2px 0 0;
    color: var(--text-2);
  }
  .cards {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(210px, 1fr));
    gap: 12px;
  }
  .card {
    display: flex;
    flex-direction: column;
    gap: 10px;
    padding: 14px 16px;
    border-radius: var(--r-lg);
    background: var(--surface);
    border: 1px solid var(--line-soft);
    text-align: left;
  }
  .card:hover {
    border-color: var(--line);
    background: color-mix(in srgb, var(--surface) 80%, var(--surface-2));
  }
  .c-head {
    display: flex;
    justify-content: space-between;
    align-items: center;
    color: var(--text-2);
    font-weight: 500;
  }
  .big {
    display: flex;
    align-items: baseline;
    gap: 6px;
    min-height: 34px;
  }
  .big strong {
    font-size: 28px;
    font-weight: 620;
    letter-spacing: -0.02em;
    line-height: 1;
  }
  .of {
    color: var(--text-2);
    font-size: var(--fs-xl);
  }
  .word {
    color: var(--text-3);
    margin-left: 2px;
  }
  .bar-seg {
    display: flex;
    gap: 2px;
    height: 6px;
    border-radius: 6px;
    overflow: hidden;
    background: var(--surface-2);
  }
  .bar-seg span {
    display: block;
  }
  .bar-seg .ok {
    background: var(--ok);
  }
  .bar-seg .warn {
    background: var(--warn);
  }
  .bar-seg .err {
    background: var(--err);
  }
  .c-foot {
    display: flex;
    gap: 12px;
    font-size: var(--fs-sm);
    font-weight: 500;
  }
  .c-foot span {
    display: inline-flex;
    align-items: center;
    gap: 5px;
  }
  .c-err {
    color: var(--err);
    font-size: var(--fs-sm);
  }
  .muted {
    color: var(--text-3);
  }
  .cols {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(420px, 1fr));
    gap: 12px;
    margin-top: 12px;
  }
  .panel {
    border-radius: var(--r-lg);
    background: var(--surface);
    border: 1px solid var(--line-soft);
    overflow: hidden;
    align-self: start;
  }
  .p-head {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 12px 16px;
    border-bottom: 1px solid var(--line-soft);
  }
  h3 {
    margin: 0;
    font-size: var(--fs-md);
    font-weight: 600;
  }
  .pill {
    padding: 0 7px;
    border-radius: 10px;
    font-size: var(--fs-xs);
    font-weight: 600;
    line-height: 18px;
  }
  .pill.err {
    background: var(--err-bg);
    color: var(--err);
  }
  .pill.warn {
    background: var(--warn-bg);
    color: var(--warn);
  }
  .link {
    margin-left: auto;
    color: var(--accent);
    font-size: var(--fs-sm);
  }
  .link:hover {
    text-decoration: underline;
  }
  .p-empty {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 16px;
    color: var(--text-2);
  }
  .p-empty.ok :global(.icon) {
    color: var(--ok);
  }
  .line {
    display: flex;
    align-items: center;
    gap: 10px;
    width: 100%;
    padding: 9px 16px;
    border-bottom: 1px solid var(--line-soft);
    text-align: left;
  }
  .line:last-child {
    border-bottom: 0;
  }
  .line:hover {
    background: var(--hover);
  }
  .line.ev {
    align-items: flex-start;
  }
  .w-ico {
    padding-top: 2px;
  }
  .l-main {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .l-name {
    font-weight: 500;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .l-sub {
    color: var(--text-3);
    font-size: var(--fs-sm);
  }
  .l-msg {
    color: var(--text-2);
    font-size: var(--fs-sm);
    display: -webkit-box;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    -webkit-box-orient: vertical;
    overflow: hidden;
  }
  .l-status {
    font-weight: 500;
    white-space: nowrap;
  }
  .l-meta {
    color: var(--text-3);
    font-size: var(--fs-sm);
    white-space: nowrap;
  }
</style>
