<script lang="ts">
  import { acquire, release, type LiveTable } from '../../lib/livetable.svelte'
  import { age, cellText } from '../../lib/format'
  import { isDone, rowTone, toneFor } from '../../lib/status'
  import { app } from '../../lib/state.svelte'
  import type { Row } from '../../lib/types'

  // A live list of pods, chosen by a label or field selector.
  let {
    ctx,
    namespace = '',
    labelSelector = '',
    fieldSelector = '',
    match,
    title = 'Pods',
    note = '',
    showNode = true,
  }: {
    ctx: string
    namespace?: string
    labelSelector?: string
    fieldSelector?: string
    match?: (r: Row) => boolean
    title?: string
    note?: string
    showNode?: boolean
  } = $props()

  let table = $state<LiveTable | null>(null)
  $effect(() => {
    const t = acquire({ context: ctx, key: 'pods', namespace, labelSelector, fieldSelector })
    table = t
    return () => release(t)
  })

  let rows = $derived((table?.rows ?? []).filter((r) => (match ? match(r) : true)).sort((a, b) => a.name.localeCompare(b.name)))
  function idx(name: string) {
    return table?.columns.findIndex((c) => c.name === name) ?? -1
  }
</script>

<section class="d-sec">
  <h3>{title} <span class="note">{table?.loaded ? rows.length : ''}{note ? `  ${note}` : ''}</span></h3>
  {#if !table?.loaded}
    <div class="spinner"></div>
  {:else if table.status === 'error'}
    <p class="tone-err">{table.error}</p>
  {:else if rows.length === 0}
    <p class="muted">No pods.</p>
  {:else}
    {@const ri = idx('Ready')}
    {@const si = idx('Status')}
    {@const rsi = idx('Restarts')}
    {@const ni = idx('Node')}
    <table class="mtable">
      <thead>
        <tr>
          <th>Name</th>
          {#if !namespace}<th>Namespace</th>{/if}
          <th>Ready</th><th>Status</th><th>Restarts</th>
          {#if showNode}<th>Node</th>{/if}
          <th class="r">Age</th>
        </tr>
      </thead>
      <tbody>
        {#each rows.slice(0, 200) as r (r.uid)}
          {@const tone = rowTone(table.columns, r.cells)}
          {@const done = isDone(table.columns, r.cells)}
          <tr class="click" onclick={() => app.openObject(ctx, 'pods', r.namespace, r.name)}>
            <td><span class="nm"><span class="dot {tone}"></span><span class="linkish">{r.name}</span></span></td>
            {#if !namespace}<td class="muted">{r.namespace}</td>{/if}
            <td class="tone-{toneFor('Ready', cellText(r.cells[ri]), done)}">{cellText(r.cells[ri])}</td>
            <td class="tone-{toneFor('Status', cellText(r.cells[si]))}">{cellText(r.cells[si])}</td>
            <td class="tone-{toneFor('Restarts', cellText(r.cells[rsi]))}">{cellText(r.cells[rsi])}</td>
            {#if showNode}<td class="muted">{ni >= 0 ? cellText(r.cells[ni]) : ''}</td>{/if}
            <td class="r muted">{age(r.created, app.now)}</td>
          </tr>
        {/each}
      </tbody>
    </table>
    {#if rows.length > 200}<p class="muted">Showing 200 of {rows.length} pods.</p>{/if}
  {/if}
</section>

<style>
  .click {
    cursor: pointer;
  }
  .click:hover td {
    background: var(--hover);
  }
  .nm {
    display: inline-flex;
    align-items: center;
    gap: 8px;
  }
  .nm .dot {
    width: 6px;
    height: 6px;
  }
  .r {
    text-align: right;
  }
  td {
    white-space: nowrap;
  }
</style>
