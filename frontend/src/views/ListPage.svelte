<script lang="ts">
  import { tick, untrack } from 'svelte'
  import Icon from '../components/Icon.svelte'
  import NamespacePicker from '../components/NamespacePicker.svelte'
  import VirtualList from '../components/VirtualList.svelte'
  import EventsTable from '../components/EventsTable.svelte'
  import { acquire, release, type LiveTable } from '../lib/livetable.svelte'
  import { KIND_DOCS } from '../lib/kinddocs'
  import { LOG_WORKLOADS } from '../lib/logsources'
  import { age, cellText, columnLabel } from '../lib/format'
  import { isDone, rowTone, toneFor } from '../lib/status'
  import { RowFilter, RowSorter, nameValue, sortValue, type SortValue } from '../lib/tablesort'
  import { stepSelection } from '../lib/selection'
  import { app } from '../lib/state.svelte'
  import type { ClusterInfo, ClusterRoute, Row } from '../lib/types'

  let { route, info }: { route: ClusterRoute; info: ClusterInfo } = $props()

  let kind = $derived(info.kinds.find((k) => k.key === route.key))
  let ns = $derived(kind?.namespaced ? app.namespace(route.ctx) : '')

  let isEvents = $derived(route.key === 'events')

  let table = $state<LiveTable | null>(null)
  $effect(() => {
    if (!kind) return
    const t = acquire({ context: route.ctx, key: kind.key, namespace: ns, includeObject: kind.key === 'events' })
    table = t
    return () => release(t)
  })

  let filter = $state('')
  let wide = $state(false)
  // The column that the user sorts by. null: the default sort, see sortCol.
  let sortBy = $state<string | null>(null)
  let sortDesc = $state(false)
  // The object that the arrow keys selected, see sel.
  let selUid = $state('')
  let filterEl: HTMLInputElement | undefined = $state()
  let vlist: VirtualList<Row> | undefined = $state()

  interface DCol {
    id: string
    label: string
    idx: number
    type: 'ns' | 'name' | 'age' | 'cell'
    width: number
    right: boolean
    desc: string
  }

  // The column widths come from the text of the rows. A long table measures
  // them when it loads, not for each change: if the widths moved with the
  // data, all rows in view would get a new layout many times each second.
  // A short table follows its data, which costs little.
  const SAMPLE = 400
  let measured = $derived(table ? (table.rows.length <= SAMPLE ? table.rows : table.columns) : null)

  let cols = $derived.by((): DCol[] => {
    if (!table) return []
    measured
    const out: DCol[] = []
    const rows = untrack(() => table!.rows)
    const sample = rows.length > SAMPLE ? rows.slice(0, SAMPLE) : rows
    const measure = (label: string, get: (r: Row) => string, min = 56, max = 420) => {
      let m = label.length * 7.3 + 30
      for (const r of sample) m = Math.max(m, get(r).length * 7.1 + 26)
      return Math.round(Math.min(max, Math.max(min, m)))
    }
    if (kind?.namespaced && !ns) {
      out.push({ id: '_ns', label: 'Namespace', idx: -1, type: 'ns', width: measure('Namespace', (r) => r.namespace, 90, 240), right: false, desc: '' })
    }
    table.columns.forEach((c, i) => {
      if (!wide && c.priority > 0) return
      const lname = c.name.toLowerCase()
      if (i === 0 && lname === 'name') {
        out.push({ id: '_name', label: 'Name', idx: 0, type: 'name', width: measure('Name', (r) => r.name, 160, 460) + 16, right: false, desc: c.description })
      } else if (lname === 'age') {
        out.push({ id: '_age', label: 'Age', idx: i, type: 'age', width: 70, right: true, desc: c.description })
      } else {
        const numeric = c.type === 'integer' || c.type === 'number'
        out.push({
          id: 'c' + i,
          label: columnLabel(c.name),
          idx: i,
          type: 'cell',
          width: measure(c.name, (r) => cellText(r.cells[i]), 56, 380),
          right: numeric,
          desc: c.description,
        })
      }
    })
    if (!out.some((c) => c.type === 'name')) {
      out.unshift({ id: '_name', label: 'Name', idx: -1, type: 'name', width: measure('Name', (r) => r.name, 160, 460) + 16, right: false, desc: '' })
    }
    return out
  })

  // Each column keeps its measured width. In a wide window the spare width
  // goes to the last column when it holds text: it can then show more of a
  // long value. A last column with a number or an age aligns to the right.
  // It keeps its width, so that it stays next to its neighbor, and the spare
  // width goes to an empty track before the actions.
  let template = $derived.by(() => {
    const last = cols.length - 1
    const grow = last >= 0 && !cols[last].right
    const tracks = cols.map((c, i) => (grow && i === last ? `minmax(${c.width}px, 1fr)` : `${c.width}px`))
    return `${tracks.join(' ')} ${grow ? '0' : 'minmax(0, 1fr)'} 36px`
  })
  let minWidth = $derived(cols.reduce((n, c) => n + c.width, 0) + 36 + 24)

  // The sort value of a row for one column. A namespace has the name as its
  // second text, so that the objects of one namespace are in the order of
  // their names.
  function sortValueOf(r: Row, c: DCol): SortValue {
    if (c.type === 'age') return { n: -Date.parse(r.created), s: '' }
    if (c.type === 'ns') return nameValue(r.namespace, r.name)
    if (c.type === 'name') return nameValue(r.name)
    return sortValue(cellText(r.cells[c.idx]))
  }

  // The filter and the sort keep their work for each row, see tablesort.ts.
  const rowFilter = new RowFilter<Row>((r) => [r.name, r.namespace, ...r.cells.map(cellText)].join('\n'))
  const sorter = new RowSorter<Row>((r) => r.ord ?? 0)

  type Pred = (r: Row) => boolean
  let preds = $derived(
    filter
      .trim()
      .split(/\s+/)
      .filter(Boolean)
      .map((t): Pred => {
        if (t.includes('=')) {
          const neg = t.includes('!=')
          const [k, v] = t.split(neg ? '!=' : '=')
          return (r) => {
            const lv = r.labels?.[k]
            return neg ? lv !== v : v === '' ? lv !== undefined : lv === v
          }
        }
        const tl = t.toLowerCase()
        return (r) => rowFilter.haystack(r).includes(tl)
      }),
  )

  let matching = $derived.by(() => {
    if (!table) return []
    const ps = preds
    if (!ps.length) return table.rows
    return table.rows.filter((r) => {
      for (const p of ps) if (!p(r)) return false
      return true
    })
  })

  // A list always has a sort, and the header shows it. Before the user
  // sorts by a column, the sort is by the namespace and then the name when
  // the list shows the namespaces, and by the name when it does not. A new
  // object then goes to its place, not to the end of the list. The events
  // have their own table and their own order.
  let defaultSort = $derived(isEvents ? '' : cols.some((c) => c.id === '_ns') ? '_ns' : '_name')
  let sortCol = $derived(cols.find((x) => x.id === sortBy) ?? cols.find((x) => x.id === defaultSort))
  let desc = $derived(sortDesc && sortCol?.id === sortBy)
  // The sort depends on the column, not on its measured width.
  let sortSpec = $derived(sortCol ? `${sortCol.id}:${sortCol.type}:${sortCol.idx}:${desc ? 'd' : 'a'}` : '')

  let filtered = $derived.by(() => {
    const rows = matching
    if (!sortSpec) return rows
    const c = untrack(() => sortCol)!
    return sorter.sort(rows, sortSpec, (r) => sortValueOf(r, c), desc)
  })

  // A click on a header sorts by its column: first up, then down. The next
  // click goes back to the default sort.
  function setSort(id: string) {
    if (sortCol?.id !== id) {
      sortBy = id
      sortDesc = false
    } else if (!desc) {
      sortBy = id
      sortDesc = true
    } else {
      sortBy = null
      sortDesc = false
    }
  }

  // The selection is an object, not a row number. The list has a sort, so
  // an object that comes or goes moves the rows after it. A row number
  // would then select a different object, and Enter would open it.
  //
  // selAt is the last row of the selected object. When the object goes
  // away, no row is selected, and the arrow keys continue from selAt.
  let selAt = -1
  let sel = $derived.by(() => {
    if (!selUid) return -1
    const i = filtered.findIndex((r) => r.uid === selUid)
    if (i >= 0) selAt = i
    return i
  })

  function open(r: Row, tab?: string) {
    if (!kind) return
    app.openObject(route.ctx, kind.key, r.namespace, r.name, tab)
  }

  async function moveSel(d: number) {
    const i = stepSelection(filtered.length, sel, selAt, d)
    if (i < 0) return
    selUid = filtered[i].uid
    selAt = i
    await tick()
    vlist?.scrollToIndex(i)
  }

  function onKey(e: KeyboardEvent) {
    if (app.paletteOpen || app.settingsOpen || app.switcherOpen || app.customizing) return
    const inInput = (e.target as HTMLElement)?.tagName === 'INPUT'
    if (e.key === '/' && !inInput) {
      e.preventDefault()
      filterEl?.focus()
    } else if (e.key === 'ArrowDown') {
      e.preventDefault()
      moveSel(1)
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      moveSel(-1)
    } else if (e.key === 'PageDown') {
      e.preventDefault()
      moveSel(20)
    } else if (e.key === 'PageUp') {
      e.preventDefault()
      moveSel(-20)
    } else if (e.key === 'Enter' && sel >= 0 && filtered[sel]) {
      e.preventDefault()
      open(filtered[sel])
    } else if (e.key === 'Escape' && inInput && filter) {
      filter = ''
    }
  }

  $effect(() => {
    filter
    selUid = ''
    selAt = -1
  })

  // The state of the watch, as a word. The tooltip starts with the word,
  // because a narrow window shows only the dot.
  const WATCH_WORDS = { loading: 'Loading', live: 'Live', reconnecting: 'Reconnecting', error: 'Not live' }
  let watch = $derived(table?.status ?? 'loading')
  // A narrow bar has no room for the word. The limit is the width of the
  // bar in a window of 1000 px with the default sidebar. The width of the
  // window is not sufficient, because the user can make the sidebar wider.
  const WORD_MIN_BAR = 710
  let barWidth = $state(0)
  let compact = $derived(barWidth > 0 && barWidth <= WORD_MIN_BAR)
  let watchTitle = $derived.by(() => {
    const note = watch === 'live' ? 'changes appear as they happen' : table?.error
    return note ? `${WATCH_WORDS[watch]}: ${note}` : WATCH_WORDS[watch]
  })

  let apiVersion = $derived(kind ? (kind.group ? `${kind.group}/${kind.version}` : kind.version) : '')
  let doc = $derived(kind && app.settings.kindNotes ? KIND_DOCS[kind.key] : '')
</script>

<svelte:window onkeydown={onKey} />

<div class="page">
  <header class="bar drag" bind:clientWidth={barWidth}>
    <!-- The name of the list comes first, at the same place as the title of
         the other pages. The filter is next to it, above the names that it
         filters. -->
    <div class="title">
      <h1>{kind?.label ?? route.key}</h1>
      {#if table?.loaded}
        <span class="count num" title={table.complete ? 'Shown and total' : 'The list is still loading'}
          >{filter ? `${filtered.length} of ${table.rows.length}` : table.rows.length}{table.complete ? '' : '…'}</span>
        {#if table.truncated}
          <span
            class="cut"
            title="The cluster has more objects than this list can show. The list has the first 20,000 objects that the API server returned, and the objects that changed after that.{kind?.namespaced
              ? ' Pick a namespace to see all objects of that namespace.'
              : ''}">Not all objects are shown</span>
        {/if}
      {/if}
    </div>
    <label class="field filter no-drag" title="Text matches name, namespace and columns. Use key=value or key!=value to match labels.">
      <Icon name="filter" size={13} />
      <input bind:this={filterEl} bind:value={filter} placeholder={kind ? `Filter ${kind.label.toLowerCase()}` : 'Filter'} spellcheck="false" autocomplete="off" />
      {#if filter}
        <button class="x" onclick={() => (filter = '')} title="Clear"><Icon name="x" size={12} /></button>
      {:else}
        <span class="kbd">/</span>
      {/if}
    </label>
    <div class="tools no-drag">
      {#if kind?.namespaced}<NamespacePicker ctx={route.ctx} />{/if}
      {#if !isEvents && table && table.columns.some((c) => c.priority > 0)}
        <button class="btn ghost" class:on={wide} onclick={() => (wide = !wide)} title="Show more columns">Wide</button>
      {/if}
    </div>
    <!-- The state of the watch has a word. A dot alone looks like the health
         dot of a row. A kind that the cluster does not have has no watch,
         thus it has no state. -->
    {#if kind}
      <span class="live" class:compact class:warn={watch === 'reconnecting'} class:err={watch === 'error'} role="status" title={watchTitle}>
        {#if watch === 'loading'}<span class="spinner"></span>
        {:else}<span class="dot {watch === 'live' ? 'ok' : watch === 'reconnecting' ? 'warn pulse' : 'err'}"></span>{/if}
        <span class="word">{WATCH_WORDS[watch]}</span>
      </span>
    {/if}
  </header>

  {#if doc || apiVersion}
    <div class="about">
      {#if doc}<p>{doc}</p>{/if}
      <span class="api mono" title="API version and kind">{apiVersion} {kind?.kind}</span>
    </div>
  {/if}

  {#if !kind}
    <div class="empty"><strong>This cluster has no resource “{route.key}”.</strong></div>
  {:else if table?.status === 'error' && !table.rows.length}
    <div class="empty">
      <Icon name="alert" size={20} />
      <strong>Bunting cannot list {kind.label.toLowerCase()}.</strong>
      <span class="selectable">{table.error}</span>
      <button class="btn" onclick={() => table?.retry()}>Try again</button>
    </div>
  {:else if isEvents && table}
    <EventsTable ctx={route.ctx} rows={filtered} showNamespace={!ns} loading={!table.loaded} />
  {:else if table}
    <VirtualList
      bind:this={vlist}
      items={filtered}
      key={(r) => r.uid}
      rowHeight={30}
      headerHeight={32}
      {minWidth}
      view={`${sortSpec}|${ns}|${filter}`}>
      {#snippet header()}
        <div class="thead" style="grid-template-columns:{template}">
          {#each cols as c (c.id)}
            <button class="th" class:right={c.right} class:sorted={sortCol?.id === c.id} title={c.desc} onclick={() => setSort(c.id)}>
              <span>{c.label}</span>
              {#if sortCol?.id === c.id}<span class="arrow">{desc ? '↓' : '↑'}</span>{/if}
            </button>
          {/each}
          <span></span>
          <span></span>
        </div>
      {/snippet}
      {#snippet row(r: Row, i: number)}
        {@const tone = table ? rowTone(table.columns, r.cells) : ''}
        {@const done = table ? isDone(table.columns, r.cells) : false}
        <div
          class="tr"
          class:sel={i === sel}
          class:deleting={r.deleting}
          style="grid-template-columns:{template}"
          role="row"
          tabindex="-1"
          onclick={() => open(r)}
          onkeydown={() => {}}>
          {#each cols as c (c.id)}
            {#if c.type === 'name'}
              <span class="td name" title={r.name}>
                <span class="dot {r.deleting ? 'warn pulse' : tone}"></span>
                <span class="nm">{r.name}</span>
              </span>
            {:else if c.type === 'ns'}
              <span class="td ns" title={r.namespace}>{r.namespace}</span>
            {:else if c.type === 'age'}
              <span class="td right num muted" title={r.created}>{age(r.created, app.now)}</span>
            {:else}
              {@const v = cellText(r.cells[c.idx])}
              <span class="td tone-{toneFor(c.label, v, done)}" class:right={c.right} class:num={c.right} title={v}>{v}</span>
            {/if}
          {/each}
          <span></span>
          <span class="td act">
            {#if kind.key === 'pods' || LOG_WORKLOADS.includes(kind.key)}
              <button
                class="icon-btn mini"
                title={kind.key === 'pods' ? 'Logs' : 'Logs of all pods'}
                onclick={(e) => {
                  e.stopPropagation()
                  open(r, 'logs')
                }}><Icon name="logs" size={14} /></button>
            {/if}
          </span>
        </div>
      {/snippet}
      {#snippet empty()}
        <div class="empty">
          {#if !table?.loaded}
            <div class="spinner"></div>
          {:else if filter}
            <strong>No {kind.label.toLowerCase()} match “{filter}”.</strong>
          {:else}
            <strong>No {kind.label.toLowerCase()}{ns ? ` in ${ns}` : ''}.</strong>
            {#if ns}<button class="btn" onclick={() => app.setNamespace(route.ctx, '')}>Show all namespaces</button>{/if}
          {/if}
        </div>
      {/snippet}
    </VirtualList>
  {/if}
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
    gap: 10px;
    padding: 0 14px 0 20px;
  }
  /* In a narrow window the filter gets smaller first. The title gets
     shorter only when the filter has its minimum width. */
  .filter {
    flex: 0 1000 250px;
    min-width: 130px;
    margin-left: 6px;
  }
  .x {
    display: grid;
    place-items: center;
    color: var(--text-3);
  }
  .live {
    flex: none;
    display: flex;
    align-items: center;
    gap: 6px;
    margin-left: 4px;
    color: var(--text-3);
    font-size: var(--fs-sm);
    white-space: nowrap;
  }
  .live.warn {
    color: var(--warn);
  }
  .live.err {
    color: var(--err);
  }
  /* A narrow bar has no room for the word. The title is more important. */
  .live.compact .word {
    display: none;
  }
  .title {
    display: flex;
    align-items: baseline;
    gap: 9px;
    min-width: 0;
  }
  h1 {
    margin: 0;
    font-size: var(--fs-lg);
    font-weight: 620;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .count {
    color: var(--text-3);
    font-size: var(--fs-sm);
    white-space: nowrap;
  }
  .cut {
    padding: 1px 7px;
    border-radius: 999px;
    background: var(--warn-bg);
    color: var(--warn);
    font-size: var(--fs-xs);
    white-space: nowrap;
  }
  .tools {
    flex: none;
    display: flex;
    align-items: center;
    gap: 8px;
    margin-left: auto;
  }
  .about {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 24px;
    padding: 0 20px 10px;
    border-bottom: 1px solid var(--line-soft);
  }
  /* The limit is long enough for most explanations to fit in one line. An
     explanation that needs two lines breaks into lines of similar length,
     where the web view can do that. */
  .about p {
    margin: 0;
    max-width: 120ch;
    color: var(--text-3);
    font-size: var(--fs-sm);
    text-wrap: pretty;
  }
  .api {
    color: var(--text-3);
    font-size: 11px;
    white-space: nowrap;
  }
  .thead {
    position: sticky;
    top: 0;
    z-index: 2;
    display: grid;
    height: 32px;
    padding: 0 12px;
    background: var(--bg);
    border-bottom: 1px solid var(--line);
  }
  .th {
    display: flex;
    align-items: center;
    gap: 4px;
    padding: 0 8px;
    color: var(--text-3);
    font-size: var(--fs-sm);
    font-weight: 500;
    white-space: nowrap;
    overflow: hidden;
  }
  .th:hover,
  .th.sorted {
    color: var(--text);
  }
  .th.right {
    justify-content: flex-end;
  }
  .arrow {
    font-size: 11px;
  }
  .tr {
    display: grid;
    height: 30px;
    padding: 0 12px;
    align-items: center;
    border-bottom: 1px solid var(--line-soft);
  }
  .tr:hover {
    background: var(--hover);
  }
  .tr.sel {
    background: var(--selected);
  }
  .tr.deleting {
    opacity: 0.55;
  }
  .td {
    padding: 0 8px;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    min-width: 0;
  }
  .td.right {
    text-align: right;
  }
  .td.muted,
  .td.ns {
    color: var(--text-2);
  }
  .td.name {
    display: flex;
    align-items: center;
    gap: 8px;
    font-weight: 500;
  }
  .td.name .dot {
    width: 6px;
    height: 6px;
  }
  .td.name .dot:not(.ok):not(.warn):not(.err) {
    background: var(--line);
  }
  .nm {
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .act {
    display: flex;
    justify-content: flex-end;
    padding: 0;
  }
  .icon-btn.mini {
    width: 24px;
    height: 24px;
    opacity: 0;
  }
  .tr:hover .icon-btn.mini,
  .tr.sel .icon-btn.mini {
    opacity: 1;
  }
</style>
