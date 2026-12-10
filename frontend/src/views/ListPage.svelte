<script lang="ts">
  import { tick, untrack } from 'svelte'
  import Icon from '../components/Icon.svelte'
  import NamespacePicker from '../components/NamespacePicker.svelte'
  import VirtualList from '../components/VirtualList.svelte'
  import EventsTable from '../components/EventsTable.svelte'
  import { acquire, release, type LiveTable } from '../lib/livetable.svelte'
  import { KIND_DOCS } from '../lib/kinddocs'
  import { age, cellText } from '../lib/format'
  import { isDone, rowTone, toneFor } from '../lib/status'
  import { RowFilter, RowSorter, sortValue, type SortValue } from '../lib/tablesort'
  import { app } from '../lib/state.svelte'
  import type { ClusterInfo, ClusterRoute, Row } from '../lib/types'

  let { route, info }: { route: ClusterRoute; info: ClusterInfo } = $props()

  let kind = $derived(info.kinds.find((k) => k.key === route.key))
  let ns = $derived(kind?.namespaced ? app.namespace(route.ctx) : '')

  // CRD printer columns often come in capitals ("READY", "MESSAGE"). Show them in
  // sentence case like the built-in columns, but keep short acronyms.
  const ACRONYMS = new Set(['CIDR', 'CIDRS', 'FQDN', 'UUID', 'ARN', 'HTTP', 'HTTPS'])
  function headerLabel(n: string): string {
    if (/[a-z]/.test(n) || n.length <= 3 || ACRONYMS.has(n)) return n
    return n.charAt(0) + n.slice(1).toLowerCase()
  }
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
  let sortBy = $state<string | null>(null)
  let sortDesc = $state(false)
  let sel = $state(-1)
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
          label: headerLabel(c.name),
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

  let template = $derived(cols.map((c, i) => (i === cols.length - 1 ? `minmax(${c.width}px, 1fr)` : `${c.width}px`)).join(' ') + ' 36px')
  let minWidth = $derived(cols.reduce((n, c) => n + c.width, 0) + 36 + 24)

  // The sort value of a row for one column.
  function sortValueOf(r: Row, c: DCol): SortValue {
    if (c.type === 'age') return { n: -Date.parse(r.created), s: '' }
    return sortValue(c.type === 'ns' ? r.namespace : c.type === 'name' ? r.name : cellText(r.cells[c.idx]))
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

  let sortCol = $derived(sortBy ? cols.find((x) => x.id === sortBy) : undefined)
  // The sort depends on the column, not on its measured width.
  let sortSpec = $derived(sortCol ? `${sortCol.id}:${sortCol.type}:${sortCol.idx}:${sortDesc ? 'd' : 'a'}` : '')

  let filtered = $derived.by(() => {
    const rows = matching
    if (!sortSpec) return rows
    const c = untrack(() => sortCol)!
    return sorter.sort(rows, sortSpec, (r) => sortValueOf(r, c), sortDesc)
  })

  function setSort(id: string) {
    if (sortBy === id) {
      if (sortDesc) {
        sortBy = null
        sortDesc = false
      } else sortDesc = true
    } else {
      sortBy = id
      sortDesc = false
    }
  }

  function open(r: Row, tab?: string) {
    if (!kind) return
    app.openObject(route.ctx, kind.key, r.namespace, r.name, tab)
  }

  async function moveSel(d: number) {
    if (!filtered.length) return
    sel = Math.min(filtered.length - 1, Math.max(0, sel + d))
    await tick()
    vlist?.scrollToIndex(sel)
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
    sel = -1
  })

  let apiVersion = $derived(kind ? (kind.group ? `${kind.group}/${kind.version}` : kind.version) : '')
  let doc = $derived(kind ? KIND_DOCS[kind.key] : '')
</script>

<svelte:window onkeydown={onKey} />

<div class="page">
  <header class="bar drag">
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
    <div class="tools no-drag">
      {#if kind?.namespaced}<NamespacePicker ctx={route.ctx} />{/if}
      <label class="field filter" title="Text matches name, namespace and columns. Use key=value or key!=value to match labels.">
        <Icon name="filter" size={13} />
        <input bind:this={filterEl} bind:value={filter} placeholder="Filter" spellcheck="false" autocomplete="off" />
        {#if filter}
          <button class="x" onclick={() => (filter = '')} title="Clear"><Icon name="x" size={12} /></button>
        {:else}
          <span class="kbd">/</span>
        {/if}
      </label>
      {#if !isEvents && table && table.columns.some((c) => c.priority > 0)}
        <button class="btn ghost" class:on={wide} onclick={() => (wide = !wide)} title="Show more columns">Wide</button>
      {/if}
      <span class="live" title={table?.status === 'live' ? 'Live: changes appear as they happen' : table?.error || ''}>
        {#if table?.status === 'loading'}<span class="spinner"></span>
        {:else if table?.status === 'live'}<span class="dot ok"></span>
        {:else if table?.status === 'reconnecting'}<span class="dot warn pulse"></span>
        {:else}<span class="dot err"></span>{/if}
      </span>
    </div>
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
      {minWidth}>
      {#snippet header()}
        <div class="thead" style="grid-template-columns:{template}">
          {#each cols as c (c.id)}
            <button class="th" class:right={c.right} class:sorted={sortBy === c.id} title={c.desc} onclick={() => setSort(c.id)}>
              <span>{c.label}</span>
              {#if sortBy === c.id}<span class="arrow">{sortDesc ? '↓' : '↑'}</span>{/if}
            </button>
          {/each}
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
          <span class="td act">
            {#if kind.key === 'pods'}
              <button
                class="icon-btn mini"
                title="Logs"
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
    justify-content: space-between;
    gap: 16px;
    padding: 0 14px 0 20px;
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
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .filter {
    width: 220px;
  }
  .x {
    display: grid;
    place-items: center;
    color: var(--text-3);
  }
  .live {
    display: grid;
    place-items: center;
    width: 18px;
  }
  .about {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 24px;
    padding: 0 20px 10px;
    border-bottom: 1px solid var(--line-soft);
  }
  .about p {
    margin: 0;
    max-width: 78ch;
    color: var(--text-3);
    font-size: var(--fs-sm);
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
