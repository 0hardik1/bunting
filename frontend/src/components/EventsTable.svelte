<script lang="ts">
  import Icon from './Icon.svelte'
  import VirtualRows from './VirtualRows.svelte'
  import { duration } from '../lib/format'
  import { RowSorter } from '../lib/tablesort'
  import { app } from '../lib/state.svelte'
  import type { Row } from '../lib/types'

  let {
    ctx,
    rows,
    showNamespace = true,
    showObject = true,
    loading = false,
    compact = false,
  }: { ctx: string; rows: Row[]; showNamespace?: boolean; showObject?: boolean; loading?: boolean; compact?: boolean } = $props()

  interface Ev {
    uid: string
    ns: string
    type: string
    reason: string
    message: string
    count: number
    first: number
    last: number
    obj: { kind: string; name: string; namespace: string; apiVersion: string; fieldPath?: string }
    source: string
  }

  const time = (s: unknown): number => {
    const t = typeof s === 'string' ? Date.parse(s) : NaN
    return isNaN(t) ? 0 : t
  }

  // A row object never changes: a change of the event makes a new row.
  // Thus the work for one row is done one time only, not for each update of
  // the list.
  const seen = new WeakMap<Row, Ev>()
  function toEv(r: Row): Ev {
    let e = seen.get(r)
    if (e) return e
    const o = r.object ?? {}
    e = {
      uid: r.uid,
      ns: r.namespace,
      type: o.type ?? '',
      reason: o.reason ?? '',
      message: (o.message ?? '').trim(),
      count: o.series?.count || o.count || 1,
      first: time(o.firstTimestamp || o.eventTime || o.metadata?.creationTimestamp || r.created),
      last: time(o.series?.lastObservedTime || o.lastTimestamp || o.eventTime || o.metadata?.creationTimestamp || r.created),
      obj: o.involvedObject ?? o.regarding ?? { kind: '', name: '', namespace: '', apiVersion: '' },
      source: o.source?.component || o.reportingComponent || '',
    }
    seen.set(r, e)
    return e
  }

  // The newest event comes first. The sorter keeps the order of the rows
  // that did not change, so an update does not sort all events again.
  const sorter = new RowSorter<Row>((r) => r.ord ?? 0)
  let sorted = $derived(sorter.sort(rows, 'last', (r) => ({ n: toEv(r).last, s: '' }), true))

  function openObj(e: Ev) {
    const k = app.kindFor(ctx, e.obj.apiVersion ?? 'v1', e.obj.kind)
    if (k) app.openObject(ctx, k.key, e.obj.namespace ?? '', e.obj.name)
  }

  function since(ms: number): string {
    return ms ? duration((app.now - ms) / 1000) : ''
  }

  // The list renders only the rows in view. Before a row is measured, its
  // height comes from the length of its message.
  let width = $state(0)
  let minWidth = $derived(!showNamespace && !showObject ? 684 : !showNamespace ? 858 : 1022)
  let msgChars = $derived.by(() => {
    const w = Math.max(width, minWidth)
    const px = !showNamespace && !showObject ? w - 424 : !showNamespace ? Math.max(260, (w - 428) * 0.7) : Math.max(260, (w - 592) * 0.7)
    return Math.max(20, px / 6.6)
  })
  // The function reads plain values only: the list calls it for each row.
  let estimate = $derived.by(() => {
    const chars = msgChars
    const two = showObject
    return (r: Row) => {
      const o = r.object
      const lines = Math.max(Math.ceil((o?.message?.length ?? 0) / chars), two && o?.involvedObject?.fieldPath ? 2 : 1)
      return 15 + lines * 19
    }
  })
</script>

{#snippet head()}
  <div class="head" class:nons={!showNamespace} class:noobj={!showObject}>
    <span>Last seen</span>
    {#if showNamespace}<span>Namespace</span>{/if}
    {#if showObject}<span>Object</span>{/if}
    <span>Reason</span>
    <span>Message</span>
    <span class="right">Count</span>
  </div>
{/snippet}

{#snippet line(e: Ev)}
  <div class="ev" class:warning={e.type === 'Warning'} class:nons={!showNamespace} class:noobj={!showObject}>
    <span class="when num" title={e.last ? new Date(e.last).toLocaleString() : ''}>{since(e.last)}</span>
    {#if showNamespace}<span class="ns" title={e.ns}>{e.ns}</span>{/if}
    {#if showObject}
      <span class="obj">
        <button class="olink linkish" onclick={() => openObj(e)} tabindex="-1" title="{e.obj.kind} {e.obj.name}"
          ><span class="k">{e.obj.kind}</span> {e.obj.name}</button>
        {#if e.obj.fieldPath}<span class="fp mono">{e.obj.fieldPath}</span>{/if}
      </span>
    {/if}
    <span class="reason" class:tone-warn={e.type === 'Warning'}>
      {#if e.type === 'Warning'}<Icon name="alert" size={13} />{/if}{e.reason}
    </span>
    <span class="msg selectable">{e.message}</span>
    <span class="cnt num" title={e.count > 1 ? `${e.count} times in ${duration((e.last - e.first) / 1000)}` : 'Once'}>
      {#if e.count > 1}×{e.count}<span class="over">in {duration((e.last - e.first) / 1000)}</span>{/if}
    </span>
  </div>
{/snippet}

{#snippet none()}
  <div class="empty">
    {#if loading}<div class="spinner"></div>
    {:else}<strong>No events.</strong><span>The cluster keeps events for about one hour. Quiet is good.</span>{/if}
  </div>
{/snippet}

{#if compact}
  <div class="events compact">
    {@render head()}
    {#each sorted as r (r.uid)}
      {@render line(toEv(r))}
    {:else}
      {@render none()}
    {/each}
  </div>
{:else}
  <VirtualRows items={sorted} key={(r) => r.uid} {estimate} header={head} headerHeight={32} {minWidth} empty={none} bind:width>
    {#snippet row(r)}{@render line(toEv(r))}{/snippet}
  </VirtualRows>
{/if}

<style>
  .head,
  .ev {
    display: grid;
    grid-template-columns: 72px 150px minmax(170px, 1.1fr) 150px minmax(260px, 2.6fr) 110px;
    gap: 0 14px;
    padding: 0 20px;
  }
  .head.nons,
  .ev.nons {
    grid-template-columns: 72px minmax(170px, 1.1fr) 150px minmax(260px, 2.6fr) 110px;
  }
  .head.nons.noobj,
  .ev.nons.noobj {
    grid-template-columns: 72px 160px minmax(260px, 1fr) 110px;
  }
  .head {
    position: sticky;
    top: 0;
    z-index: 2;
    height: 32px;
    align-items: center;
    background: var(--bg);
    border-bottom: 1px solid var(--line);
    color: var(--text-3);
    font-size: var(--fs-sm);
    font-weight: 500;
  }
  .compact .head {
    position: static;
  }
  .ev {
    padding-top: 7px;
    padding-bottom: 7px;
    border-bottom: 1px solid var(--line-soft);
    align-items: start;
  }
  .ev:hover {
    background: var(--hover);
  }
  .ev.warning {
    background: linear-gradient(90deg, var(--warn-bg), transparent 30%);
  }
  .when,
  .ns {
    color: var(--text-2);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .obj {
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .obj .olink {
    max-width: 100%;
    text-align: left;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .k {
    color: var(--text-3);
  }
  .fp {
    color: var(--text-3);
    font-size: 11px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .reason {
    display: flex;
    align-items: center;
    gap: 5px;
    font-weight: 500;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .reason :global(.icon) {
    flex: none;
  }
  .msg {
    color: var(--text);
    overflow-wrap: anywhere;
  }
  .cnt {
    display: flex;
    flex-direction: column;
    align-items: flex-end;
    color: var(--text-2);
  }
  .over {
    color: var(--text-3);
    font-size: var(--fs-xs);
  }
  .right {
    text-align: right;
  }
</style>
