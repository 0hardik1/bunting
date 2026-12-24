<script lang="ts">
  import { bytes, cores, pct } from '../../lib/format'
  import { app } from '../../lib/state.svelte'
  import type { ClusterStats } from '../../lib/types'

  let { ctx, stats: s }: { ctx: string; stats: ClusterStats } = $props()

  const capacity = () => app.navigate({ view: 'cluster', ctx, page: 'capacity' })

  let ready = $derived([
    { label: 'Nodes', ok: s.nodesReady, total: s.nodes, title: 'Open the list of nodes', go: () => app.openList(ctx, 'nodes') },
    { label: 'Pods', ok: s.podsReady, total: s.pods, title: 'Open the list of pods. Finished pods are not in this number.', go: () => app.openList(ctx, 'pods') },
    {
      label: 'Workloads',
      ok: s.workloadsReady,
      total: s.workloads,
      title: 'Deployments, StatefulSets and DaemonSets. Open the list of Deployments.',
      go: () => app.openList(ctx, 'deployments.apps'),
    },
  ])
  let amounts = $derived([
    { label: 'CPU', fmt: cores, req: s.cpuRequests, use: s.cpuUsage, all: s.cpuAllocatable, unit: ' cores' },
    { label: 'Memory', fmt: bytes, req: s.memRequests, use: s.memUsage, all: s.memAllocatable, unit: '' },
  ])
</script>

<section class="box" aria-label="Cluster numbers">
  <div class="strip">
  {#each ready as c (c.label)}
    {@const bad = c.total - c.ok}
    <button class="cell" title={c.title} onclick={c.go}>
      <span class="l">{c.label}</span>
      <span class="v num"><strong>{c.ok}</strong><span class="of">/ {c.total}</span></span>
      <span class="bar" aria-hidden="true">
        {#if c.ok}<span class="ok" style="flex:{c.ok}"></span>{/if}
        {#if bad > 0}<span class="bad" style="flex:{bad}"></span>{/if}
      </span>
      <span class="f">
        {#if !c.total}None in the cluster{:else if bad > 0}<span class="tone-warn">{bad} not ready</span>{:else}All ready{/if}
      </span>
    </button>
  {/each}
  {#each amounts as c (c.label)}
    {@const p = pct(c.req, c.all)}
    <button class="cell wide" title="{c.fmt(c.req)} of {c.fmt(c.all)}{c.unit}. Requests against the allocatable {c.label === 'CPU' ? 'CPU' : 'memory'} of the nodes. Open the capacity page." onclick={capacity}>
      <span class="l">{c.label} requests</span>
      <span class="v num"><strong>{Math.round(p)}%</strong><span class="of small">{c.fmt(c.req)} / {c.fmt(c.all)}{c.unit}</span></span>
      <span class="bar" aria-hidden="true"><span class="req" class:hi={p >= 85} style="width:{p}%"></span></span>
      <span class="f num">{s.metricsAvailable ? `${Math.round(pct(c.use, c.all))}% in use now` : 'No live usage'}</span>
    </button>
  {/each}
  </div>
</section>

<style>
  .box {
    container: stats / inline-size;
  }
  /* The gaps of the row are the lines between the cells, also when the
     cells wrap to a second row. */
  .strip {
    display: flex;
    flex-wrap: wrap;
    gap: 1px;
    border-radius: var(--r-lg);
    border: 1px solid var(--line-soft);
    background: var(--line-soft);
    overflow: hidden;
  }
  .cell {
    flex: 1 1 128px;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 5px;
    padding: 10px 14px 9px;
    background: var(--surface);
    text-align: left;
  }
  .cell.wide {
    flex: 1.6 1 190px;
  }
  /* A narrow page keeps all numbers in one row: the amounts are then only
     in the tooltip. A very narrow page has two rows. */
  @container stats (max-width: 720px) {
    .cell,
    .cell.wide {
      flex: 1 1 100px;
      padding-inline: 11px 5px;
    }
    .v .small {
      display: none;
    }
  }
  @container stats (max-width: 530px) {
    .cell {
      padding-right: 11px;
      flex-basis: 30%;
    }
    .cell.wide {
      flex-basis: 40%;
    }
  }
  .cell:hover {
    background: color-mix(in srgb, var(--surface) 70%, var(--surface-2));
  }
  /* The strip cuts what is outside, so the ring goes inside. */
  .cell:focus-visible {
    box-shadow: inset 0 0 0 2px var(--accent);
  }
  .l,
  .f {
    color: var(--text-2);
    font-size: var(--fs-sm);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .f {
    color: var(--text-3);
  }
  .f .tone-warn {
    font-weight: 500;
  }
  .v {
    display: flex;
    align-items: baseline;
    gap: 5px;
    height: 24px;
    white-space: nowrap;
  }
  .v strong {
    font-size: var(--fs-xl);
    font-weight: 620;
    letter-spacing: -0.01em;
    line-height: 1.1;
  }
  .of {
    color: var(--text-2);
    font-size: var(--fs-lg);
  }
  .of.small {
    font-size: var(--fs-sm);
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .bar {
    display: flex;
    gap: 2px;
    height: 4px;
    border-radius: 4px;
    overflow: hidden;
    background: var(--surface-2);
  }
  .bar .ok {
    background: var(--ok);
  }
  .bar .bad {
    background: var(--warn);
    min-width: 4px;
  }
  .bar .req {
    background: var(--text-2);
    border-radius: 4px;
  }
  /* The same limit as on the capacity page. */
  .bar .req.hi {
    background: var(--err);
  }
</style>
