<script lang="ts">
  import { onDestroy, onMount } from 'svelte'
  import Icon from '../components/Icon.svelte'
  import { api, errText } from '../lib/api'
  import { bytes, cores, pct } from '../lib/format'
  import { app } from '../lib/state.svelte'
  import type { Amount, ClusterRoute, Summary } from '../lib/types'

  let { route }: { route: ClusterRoute } = $props()
  const ctx = route.ctx

  let s = $state<Summary | null>(null)
  let error = $state('')
  // The summary reads all nodes and all pods of the cluster. In a large
  // cluster this takes some seconds. Thus the next refresh starts only
  // after the last one is complete, it waits longer when the cluster
  // answers slowly, and there is no refresh while the window is hidden.
  const REFRESH_MS = 10_000
  let timer: ReturnType<typeof setTimeout> | undefined
  let loading = false
  let alive = true

  async function load() {
    if (loading) return
    loading = true
    clearTimeout(timer)
    const t0 = performance.now()
    try {
      const r = await api.summary(ctx)
      if (!alive) return
      s = r
      error = ''
    } catch (e) {
      if (!alive) return
      error = errText(e)
    } finally {
      loading = false
    }
    if (!document.hidden) timer = setTimeout(load, Math.max(REFRESH_MS, 5 * (performance.now() - t0)))
  }

  function onVisible() {
    if (!document.hidden) load()
    else clearTimeout(timer)
  }

  onMount(() => {
    load()
    document.addEventListener('visibilitychange', onVisible)
  })
  onDestroy(() => {
    alive = false
    clearTimeout(timer)
    document.removeEventListener('visibilitychange', onVisible)
  })

  type Fmt = (n: number) => string
  const num: Fmt = (n) => `${Math.round(n)}`

</script>

{#snippet meter(label: string, used: number, total: number, fmt: Fmt, hint = '')}
  {@const p = pct(used, total)}
  <div class="m">
    <span class="m-l">{label}</span>
    <span class="m-p num">{total ? `${Math.round(p)}%` : ''}</span>
    <span class="m-bar" title={hint}><span class="m-fill" class:hi={p >= 85} class:mid={p >= 65 && p < 85} style="width:{p}%"></span></span>
    <span class="m-v num">{fmt(used)} <span class="m-t">/ {fmt(total)}</span></span>
  </div>
{/snippet}

<!-- One cell of a node row. The value goes below the bar, and next to the
     bar only when the cell is wide enough for all three parts. -->
{#snippet cell(used: number, total: number, fmt: Fmt)}
  {@const p = pct(used, total)}
  <span class="cell">
    <span class="c">
      <span class="c-p num">{total ? `${Math.round(p)}%` : ''}</span>
      <span class="m-bar"><span class="m-fill" class:hi={p >= 85} class:mid={p >= 65 && p < 85} style="width:{p}%"></span></span>
      <span class="c-v num" title="{fmt(used)} / {fmt(total)}">{fmt(used)} <span class="m-t">/ {fmt(total)}</span></span>
    </span>
  </span>
{/snippet}

<div class="page">
  <header class="bar drag">
    <div class="title"><h1>Capacity</h1><span class="sub">Requests and limits from pod specs, usage from metrics-server</span></div>
    <button class="icon-btn no-drag" title="Refresh" onclick={load}><Icon name="refresh" /></button>
  </header>

  <div class="scroll">
    {#if error}
      <div class="empty"><Icon name="alert" size={20} /><strong>Bunting cannot read the capacity.</strong><span class="selectable">{error}</span></div>
    {:else if !s}
      <div class="empty"><div class="spinner"></div></div>
    {:else}
      <div class="grid">
        <section class="panel">
          <h3>Allocation <span class="note">requested, of allocatable</span></h3>
          {@render meter('CPU', s.cpu.requests, s.cpu.allocatable, cores, 'Sum of CPU requests of running pods')}
          {@render meter('Memory', s.memory.requests, s.memory.allocatable, bytes)}
          {@render meter('Pods', s.pods.requests, s.pods.allocatable, num)}
          <h3 class="gap">Limits <span class="note">can be more than 100%</span></h3>
          {@render meter('CPU', s.cpu.limits, s.cpu.allocatable, cores)}
          {@render meter('Memory', s.memory.limits, s.memory.allocatable, bytes)}
        </section>

        <section class="panel">
          <h3>Usage <span class="note">live, of capacity</span></h3>
          {#if s.metricsAvailable}
            {@render meter('CPU', s.cpu.usage, s.cpu.capacity, cores)}
            {@render meter('Memory', s.memory.usage, s.memory.capacity, bytes)}
            <h3 class="gap">Containers near a limit</h3>
            {#if s.hot.length === 0}
              <p class="ok"><Icon name="check" size={14} /> No container uses more than 95% of a limit.</p>
            {:else}
              {#each s.hot as h (h.namespace + h.pod + h.container + h.resource)}
                <button class="hot" onclick={() => app.openObject(ctx, 'pods', h.namespace, h.pod)}>
                  <span class="tone-err">{h.resource === 'cpu' ? 'CPU' : 'Memory'}</span>
                  <span class="h-name">{h.namespace}/{h.pod} <span class="muted">{h.container}</span></span>
                  <span class="num">{h.resource === 'cpu' ? `${cores(h.usage)} / ${cores(h.limit)}` : `${bytes(h.usage)} / ${bytes(h.limit)}`}</span>
                </button>
              {/each}
              <p class="muted small">At the memory limit the kernel stops the container (OOMKilled). At the CPU limit the container is throttled.</p>
            {/if}
          {:else}
            <p class="muted">{s.metricsError}</p>
            <p class="muted small">For kind and Docker Desktop, install metrics-server with the <span class="mono">--kubelet-insecure-tls</span> argument.</p>
          {/if}
        </section>
      </div>

      <section class="panel nodes">
        <h3>Nodes</h3>
        <!-- The header and the rows are in one box that scrolls sideways
             when the window is too narrow for all columns. -->
        <div class="n-scroll">
          <div class="n-table" class:met={s.metricsAvailable}>
            <div class="n-head">
              <span>Name</span><span>CPU requested</span><span>Memory requested</span><span>Pods</span>
              {#if s.metricsAvailable}<span>CPU used</span><span>Memory used</span>{/if}
            </div>
            {#each s.nodes as n (n.name)}
              <!-- The host part of a node name tells the nodes apart, so
                   the domain part is cut first when the column is narrow. -->
              {@const dot = n.name.indexOf('.')}
              <button class="n-row" onclick={() => app.openObject(ctx, 'nodes', '', n.name)}>
                <span class="n-name" title={n.name}
                  ><span class="dot {n.ready ? 'ok' : 'err'}"></span><span class="n-full"
                    ><span class="n-text">{dot > 0 ? n.name.slice(0, dot) : n.name}</span>{#if dot > 0}<span class="n-dom">{n.name.slice(dot)}</span>{/if}</span
                  >{#if n.roles}<span class="muted">{n.roles}</span>{/if}</span>
                {@render cell(n.cpu.requests, n.cpu.allocatable, cores)}
                {@render cell(n.memory.requests, n.memory.allocatable, bytes)}
                {@render cell(n.pods.requests, n.pods.allocatable, num)}
                {#if s.metricsAvailable}
                  {@render cell(n.cpu.usage, n.cpu.capacity, cores)}
                  {@render cell(n.memory.usage, n.memory.capacity, bytes)}
                {/if}
              </button>
            {/each}
          </div>
        </div>
      </section>
    {/if}
  </div>
</div>

<style>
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
    min-width: 0;
  }
  h1 {
    margin: 0;
    font-size: var(--fs-lg);
    font-weight: 620;
  }
  .sub {
    color: var(--text-3);
    font-size: var(--fs-sm);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .scroll {
    flex: 1;
    overflow: auto;
    padding: 8px 20px 32px;
  }
  .grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(380px, 1fr));
    gap: 12px;
  }
  .panel {
    padding: 14px 16px;
    border-radius: var(--r-lg);
    background: var(--surface);
    border: 1px solid var(--line-soft);
  }
  h3 {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    margin: 0 0 10px;
    font-size: var(--fs-md);
    font-weight: 600;
  }
  h3.gap {
    margin-top: 18px;
  }
  .note {
    color: var(--text-3);
    font-weight: 400;
    font-size: var(--fs-sm);
  }
  .m {
    display: grid;
    grid-template-columns: 64px 40px minmax(60px, 1fr) auto;
    align-items: center;
    gap: 10px;
    padding: 4px 0;
  }
  .m-l {
    color: var(--text-2);
  }
  .m-p {
    text-align: right;
    font-weight: 500;
  }
  .m-bar {
    height: 6px;
    border-radius: 6px;
    background: var(--surface-2);
    overflow: hidden;
  }
  .m-fill {
    display: block;
    height: 100%;
    background: var(--text-2);
    border-radius: 6px;
  }
  .m-fill.mid {
    background: var(--warn);
  }
  .m-fill.hi {
    background: var(--err);
  }
  .m-v {
    text-align: right;
    white-space: nowrap;
  }
  .m-t {
    color: var(--text-3);
  }
  .ok {
    display: flex;
    gap: 6px;
    align-items: center;
    color: var(--text-2);
  }
  .ok :global(.icon) {
    color: var(--ok);
  }
  .muted {
    color: var(--text-3);
  }
  .small {
    font-size: var(--fs-sm);
  }
  .hot {
    display: grid;
    grid-template-columns: 60px 1fr auto;
    gap: 10px;
    width: 100%;
    padding: 6px 0;
    text-align: left;
  }
  .hot:hover .h-name {
    text-decoration: underline;
  }
  .nodes {
    margin-top: 12px;
  }
  /* The node table. Each column is as wide as its cell needs at least
     (--cell), so a value never goes into the next column. A window that
     is too narrow for all columns scrolls the table sideways, and the
     names stay in view. */
  .n-scroll {
    overflow-x: auto;
  }
  .n-table {
    --name: 190px;
    --cell: 118px;
    --gap: 14px;
    min-width: calc(var(--name) + 3 * (var(--cell) + var(--gap)));
  }
  .n-table.met {
    min-width: calc(var(--name) + 5 * (var(--cell) + var(--gap)));
  }
  .n-head,
  .n-row {
    display: grid;
    grid-template-columns: minmax(var(--name), 1.4fr) repeat(3, minmax(calc(var(--cell) + var(--gap)), 1fr));
    align-items: center;
  }
  .met .n-head,
  .met .n-row {
    grid-template-columns: minmax(var(--name), 1.4fr) repeat(5, minmax(calc(var(--cell) + var(--gap)), 1fr));
  }
  /* The space between two columns is in the cells, not between them, so
     that the name column hides what scrolls below it. */
  .n-head span + span,
  .cell {
    padding-left: var(--gap);
  }
  .n-head span:first-child,
  .n-name {
    position: sticky;
    left: 0;
    z-index: 1;
    background: var(--surface);
  }
  .n-head {
    padding: 0 0 6px;
    color: var(--text-3);
    font-size: var(--fs-sm);
    border-bottom: 1px solid var(--line-soft);
  }
  .n-head span {
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .n-row {
    width: 100%;
    padding: 7px 0;
    border-bottom: 1px solid var(--line-soft);
    text-align: left;
  }
  .n-row:last-child {
    border-bottom: 0;
  }
  .n-row:hover {
    background: var(--hover);
  }
  .n-row:hover .n-name {
    background:
      linear-gradient(var(--hover), var(--hover)),
      var(--surface);
  }
  .n-name {
    align-self: stretch;
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
    font-weight: 500;
    white-space: nowrap;
  }
  /* The host part gets the width that it needs, and the domain part gets
     what stays. */
  .n-full {
    display: grid;
    grid-template-columns: minmax(0, max-content) minmax(0, 1fr);
    min-width: 0;
  }
  .n-text,
  .n-dom {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .n-name .muted {
    flex: none;
    font-weight: 400;
  }
  /* The cell is a container: its own width decides where the value goes. */
  .cell {
    display: block;
    min-width: 0;
    container-type: inline-size;
  }
  .c {
    display: grid;
    grid-template-columns: 34px minmax(0, 1fr);
    gap: 3px 8px;
    align-items: center;
  }
  .c-p {
    font-weight: 500;
  }
  .c-v {
    grid-column: 1 / -1;
    color: var(--text-2);
    font-size: var(--fs-sm);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  @container (min-width: 230px) {
    .c {
      grid-template-columns: 34px minmax(40px, 1fr) minmax(128px, auto);
    }
    .c-p {
      text-align: right;
    }
    .c-v {
      grid-column: auto;
      color: inherit;
      font-size: inherit;
      text-align: right;
    }
  }
</style>
