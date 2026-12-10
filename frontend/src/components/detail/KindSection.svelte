<script lang="ts" module>
  import { cellText } from '../../lib/format'
  import { RowFilter } from '../../lib/tablesort'
  import type { Kind, Row } from '../../lib/types'

  const rowFilter = new RowFilter<Row>((r) => [r.name, ...r.cells.map(cellText)].join('\n'))

  // The rows of a kind that match the words of the filter. A word that is
  // in the name of the kind ("deploy") matches all its rows. The other
  // words must be in the name or in a column of the row.
  export function matchRows(kind: Kind, rows: Row[], words: string[]): Row[] {
    if (!words.length) return rows
    const name = `${kind.label} ${kind.kind}`.toLowerCase()
    const rest = words.filter((w) => !name.includes(w))
    if (!rest.length) return rows
    return rows.filter((r) => {
      const h = rowFilter.haystack(r)
      for (const w of rest) if (!h.includes(w)) return false
      return true
    })
  }
</script>

<script lang="ts">
  import Icon from '../Icon.svelte'
  import { acquire, release, type LiveTable } from '../../lib/livetable.svelte'
  import { age, columnLabel } from '../../lib/format'
  import { isDone, rowTone, toneFor } from '../../lib/status'
  import { app } from '../../lib/state.svelte'
  import type { NamespaceKind } from '../../lib/types'

  // The objects of one kind in a namespace: a line with the kind and the
  // number of its objects. The line opens to a table of the objects.
  let {
    ctx,
    namespace,
    kind,
    scan,
    open,
    live,
    words,
    ontoggle,
  }: {
    ctx: string
    namespace: string
    kind: Kind
    // The result of the scan of the namespace for this kind.
    scan: NamespaceKind
    open: boolean
    // Watch the objects while the section is open. Without it, the section
    // shows the rows of the scan.
    live: boolean
    // The words of the filter, in lower case.
    words: string[]
    ontoggle: () => void
  } = $props()

  // The most rows that an open section shows.
  const SHOWN = 100
  // The most columns between the name and the age.
  const COLUMNS = 6
  const collator = new Intl.Collator(undefined, { numeric: true })

  let table = $state<LiveTable | null>(null)
  $effect(() => {
    if (!live) {
      table = null
      return
    }
    const t = acquire({ context: ctx, key: kind.key, namespace })
    table = t
    return () => release(t)
  })
  // The live list takes the place of the scan when its first rows are here.
  let fresh = $derived(table && table.loaded && table.status !== 'error' ? table : null)
  let columns = $derived(fresh ? fresh.columns : (scan.columns ?? []))
  let rows = $derived(fresh ? fresh.rows : (scan.rows ?? []))
  let total = $derived(fresh?.complete ? fresh.rows.length : Math.max(scan.count, rows.length))
  let more = $derived(fresh?.complete ? fresh.truncated : !!scan.more)

  let matching = $derived(matchRows(kind, rows, words))
  let filtered = $derived(matching !== rows)
  let countText = $derived((filtered ? `${matching.length.toLocaleString()} of ` : '') + total.toLocaleString() + (more ? '+' : ''))

  // The health of the rows, for the bar. Many kinds have no status column,
  // and they get no bar.
  let tones = $derived.by(() => {
    let ok = 0
    let warn = 0
    let err = 0
    for (const r of rows) {
      const t = rowTone(columns, r.cells)
      if (t === 'ok') ok++
      else if (t === 'warn') warn++
      else if (t === 'err') err++
    }
    return { ok, warn, err }
  })
  let tonesText = $derived(
    [tones.ok ? `${tones.ok} healthy` : '', tones.warn ? `${tones.warn} not ready` : '', tones.err ? `${tones.err} failing` : ''].filter(Boolean).join(', '),
  )

  // The columns between the name and the age: the ones that kubectl get
  // shows without "-o wide".
  let cols = $derived.by(() => {
    const out: { label: string; idx: number }[] = []
    columns.forEach((c, i) => {
      const n = c.name.toLowerCase()
      if (c.priority > 0 || n === 'age' || (i === 0 && n === 'name') || out.length >= COLUMNS) return
      out.push({ label: columnLabel(c.name), idx: i })
    })
    return out
  })

  let view = $derived(open ? [...matching].sort((a, b) => collator.compare(a.name, b.name)).slice(0, SHOWN) : [])

  function openList() {
    app.setNamespace(ctx, namespace)
    app.openList(ctx, kind.key)
  }
</script>

<!-- With a filter, a kind without a match is not in the list. -->
{#if !filtered || matching.length}
  <div class="ks" class:open>
    <div class="ks-head">
      <button class="ks-main" aria-expanded={open} onclick={ontoggle}>
        <span class="tw"><Icon name={open ? 'chevron-down' : 'chevron-right'} size={13} /></span>
        <span class="ks-label">{kind.label}</span>
        {#if kind.custom}<span class="ks-group mono">{kind.group}</span>{/if}
        <span class="ks-count num" title={more ? 'The namespace has more objects than this number.' : ''}>{countText}</span>
        {#if tonesText}
          <span class="ks-bar" title={tonesText}>
            {#if tones.ok}<span class="ok" style="flex:{tones.ok}"></span>{/if}
            {#if tones.warn}<span class="warn" style="flex:{tones.warn}"></span>{/if}
            {#if tones.err}<span class="err" style="flex:{tones.err}"></span>{/if}
          </span>
        {/if}
      </button>
      <button class="ks-list linkish" title="Open the list of {kind.label.toLowerCase()} in the namespace {namespace}" onclick={openList}>Open list</button>
    </div>
    {#if open}
      <div class="ks-body">
        {#if !view.length}
          <p class="muted none">No {kind.label.toLowerCase()} in this namespace now.</p>
        {:else}
          <table class="mtable">
            <thead>
              <tr>
                <th>Name</th>
                {#each cols as c (c.idx)}<th>{c.label}</th>{/each}
                <th class="r">Age</th>
              </tr>
            </thead>
            <tbody>
              {#each view as r (r.uid)}
                {@const tone = rowTone(columns, r.cells)}
                {@const done = isDone(columns, r.cells)}
                <tr class="click" class:deleting={r.deleting} onclick={() => app.openObject(ctx, kind.key, r.namespace, r.name)}>
                  <td title={r.name}><span class="nm"><span class="dot {r.deleting ? 'warn pulse' : tone}"></span><span class="linkish">{r.name}</span></span></td>
                  {#each cols as c (c.idx)}
                    {@const v = cellText(r.cells[c.idx])}
                    <td class="tone-{toneFor(c.label, v, done)}" title={v}>{v}</td>
                  {/each}
                  <td class="r muted num" title={r.created}>{age(r.created, app.now)}</td>
                </tr>
              {/each}
            </tbody>
          </table>
          {#if matching.length > SHOWN || (more && !filtered)}
            <p class="muted rest">
              The first {view.length.toLocaleString()} of {filtered ? matching.length.toLocaleString() : countText}.
              <button class="linkish" onclick={openList}>Open the list</button> to see all of them.
            </p>
          {/if}
        {/if}
      </div>
    {/if}
  </div>
{/if}

<style>
  .ks {
    border-bottom: 1px solid var(--line-soft);
  }
  .ks:last-child {
    border-bottom: 0;
  }
  .ks-head {
    display: flex;
    align-items: center;
  }
  .ks-head:hover {
    background: var(--hover);
  }
  .ks-main {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: 10px;
    height: 38px;
    padding: 0 8px 0 12px;
    text-align: left;
  }
  .tw {
    display: grid;
    place-items: center;
    width: 14px;
    color: var(--text-3);
  }
  .ks-label {
    font-weight: 560;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .ks-group {
    color: var(--text-3);
    font-size: 11px;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .ks-count {
    flex: none;
    padding: 0 7px;
    border-radius: 9px;
    background: var(--surface-2);
    color: var(--text-2);
    font-size: var(--fs-xs);
    line-height: 18px;
  }
  .ks-bar {
    flex: none;
    display: flex;
    gap: 2px;
    width: 96px;
    height: 5px;
    border-radius: 5px;
    overflow: hidden;
  }
  .ks-bar span {
    display: block;
    min-width: 3px;
  }
  .ks-bar .ok {
    background: var(--ok);
  }
  .ks-bar .warn {
    background: var(--warn);
  }
  .ks-bar .err {
    background: var(--err);
  }
  .ks-list {
    flex: none;
    margin-right: 14px;
    font-size: var(--fs-sm);
    opacity: 0;
  }
  .ks-head:hover .ks-list,
  .ks-list:focus-visible {
    opacity: 1;
  }
  .ks-body {
    padding: 2px 14px 10px 36px;
    overflow-x: auto;
  }
  .none,
  .rest {
    margin: 6px 0 2px;
    font-size: var(--fs-sm);
  }
  td {
    max-width: 340px;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .click {
    cursor: pointer;
  }
  .click:hover td {
    background: var(--hover);
  }
  .deleting {
    opacity: 0.55;
  }
  .nm {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    max-width: 100%;
  }
  .nm .linkish {
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .nm .dot {
    width: 6px;
    height: 6px;
  }
  .nm .dot:not(.ok):not(.warn):not(.err) {
    background: var(--line);
  }
  .r {
    text-align: right;
  }
</style>
