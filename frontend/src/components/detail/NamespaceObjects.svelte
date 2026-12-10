<script lang="ts">
  import { onDestroy, onMount, untrack } from 'svelte'
  import Icon from '../Icon.svelte'
  import KindSection, { matchRows } from './KindSection.svelte'
  import { api, errText } from '../../lib/api'
  import { duration } from '../../lib/format'
  import { app } from '../../lib/state.svelte'
  import type { Kind, NamespaceKind, NamespaceObjects } from '../../lib/types'

  // What a namespace contains: one line for each kind that has objects in
  // it. A line opens to the objects, and an object opens its page.
  //
  // One scan reads the first page of each kind. It is not repeated on a
  // timer, because a cluster can have more than a hundred kinds. A section
  // that the user opens watches its own kind, so its rows stay current.
  let { ctx, namespace }: { ctx: string; namespace: string } = $props()

  let scan = $state.raw<NamespaceObjects | null>(null)
  let error = $state('')
  let loading = $state(false)
  let readAt = $state(0)
  // A scan that ends after a newer one started, or after the page closed,
  // is dropped.
  let gen = 0

  async function load() {
    const g = ++gen
    loading = true
    try {
      const r = await api.namespaceObjects(ctx, namespace)
      if (g !== gen) return
      scan = r
      error = ''
      readAt = Date.now()
    } catch (e) {
      if (g !== gen) return
      error = errText(e)
    }
    loading = false
  }
  onMount(load)
  onDestroy(() => gen++)

  // After a fault in the list, read the namespace again and show it again.
  // If the page closed or a newer scan started during the read, the result
  // is not for this list.
  async function retry(reset: () => void) {
    const read = load()
    const g = gen
    await read
    if (g === gen) reset()
  }

  interface Section {
    kind: Kind
    scan: NamespaceKind
  }
  let sections = $derived.by(() => {
    const out: Section[] = []
    for (const k of scan?.kinds ?? []) {
      const kind = k.error ? undefined : app.kind(ctx, k.key)
      if (kind) out.push({ kind, scan: k })
    }
    return out
  })
  // The kinds that the scan could not list. Two kinds from different API
  // groups can have the same label ("PolicyExceptions"). Those show their
  // group. The key of a kind is the only name that is different for each.
  let unlisted = $derived.by(() => {
    const list = (scan?.kinds ?? [])
      .filter((k) => k.error)
      .map((k) => {
        const kind = app.kind(ctx, k.key)
        return { key: k.key, label: kind?.label ?? k.key, group: kind?.group ?? '', error: k.error ?? '' }
      })
    const uses = new Map<string, number>()
    for (const f of list) uses.set(f.label, (uses.get(f.label) ?? 0) + 1)
    return list.map((f) => ({ ...f, label: uses.get(f.label)! > 1 && f.group ? `${f.label} (${f.group})` : f.label }))
  })

  let objects = $derived(sections.reduce((n, s) => n + s.scan.count, 0))
  let atLeast = $derived(sections.some((s) => s.scan.more))

  // ---- Open and closed sections ----
  //
  // own has the sections that the user opened or closed one by one. Pods
  // start open. all is set by "Expand all" and "Collapse all", for the
  // sections that the user did not change after that.
  let own = $state<Record<string, boolean>>({ pods: true })
  let all = $state<boolean | null>(null)
  let filter = $state('')
  let words = $derived(filter.trim().toLowerCase().split(/\s+/).filter(Boolean))

  // With a filter, all sections that have a match are open. shut has the
  // ones that the user closed while the filter was on.
  let shut = $state<Record<string, boolean>>({})
  $effect(() => {
    if (!words.length) untrack(() => (shut = {}))
  })
  const isOpen = (key: string) => (words.length > 0 ? !shut[key] : (own[key] ?? all ?? false))
  function toggle(key: string) {
    if (words.length) shut[key] = !shut[key]
    else own[key] = !isOpen(key)
  }
  // A section that the user opened watches its kind. "Expand all" and the
  // filter show the rows of the scan: they would start a watch for each
  // kind of the namespace. The pods are live in all cases.
  const isLive = (key: string) => isOpen(key) && (key === 'pods' || own[key] === true)
  let allOpen = $derived(sections.length > 0 && sections.every((s) => own[s.kind.key] ?? all ?? false))

  function setAll(open: boolean) {
    own = {}
    all = open
  }

  let anyMatch = $derived(!words.length || sections.some((s) => matchRows(s.kind, s.scan.rows ?? [], words).length > 0))
</script>

<section class="d-sec">
  <h3>
    Objects in this namespace
    {#if scan && sections.length}
      <span class="note">{atLeast ? 'more than ' : ''}{objects.toLocaleString()} {objects === 1 ? 'object' : 'objects'} of {sections.length} {sections.length === 1 ? 'kind' : 'kinds'}</span>
    {/if}
  </h3>

  {#if error && !scan}
    <div class="state">
      <span class="tone-err"><Icon name="alert" size={15} /></span>
      <span>Bunting cannot read this namespace. <span class="selectable">{error}</span></span>
      <button class="btn" onclick={load}>Try again</button>
    </div>
  {:else if !scan}
    <div class="state"><span class="spinner"></span> Reading the kinds of this namespace</div>
  {:else}
    <!-- A fault in the list must not leave the page as it was, with the
         spinner on it: the boundary shows the fault. -->
    <svelte:boundary onerror={(e) => console.error(e)}>
      <div class="tools">
        <label class="field filter" title="Text matches the kind, the name and the columns of an object.">
          <Icon name="filter" size={13} />
          <input bind:value={filter} placeholder="Filter objects" spellcheck="false" autocomplete="off" />
          {#if filter}<button class="x" onclick={() => (filter = '')} title="Clear"><Icon name="x" size={12} /></button>{/if}
        </label>
        {#if sections.length && !words.length}
          <button class="btn ghost" onclick={() => setAll(!allOpen)}>{allOpen ? 'Collapse all' : 'Expand all'}</button>
        {/if}
        <span class="sp"></span>
        <span class="when" title="The time of the last scan of this namespace. An open section stays current.">
          {#if error}<span class="tone-err">The last scan failed.</span>{/if}
          {loading ? 'Reading' : `Read ${duration((app.now - readAt) / 1000)} ago`}
        </span>
        <button class="icon-btn" title="Read the namespace again" disabled={loading} onclick={load}><Icon name="refresh" size={15} /></button>
      </div>

      {#if !sections.length}
        <p class="muted">This namespace has no objects. Events are not in this list.</p>
      {:else if !anyMatch}
        <p class="muted">No objects match “{filter.trim()}”.</p>
      {:else}
        <div class="kinds panel-box">
          {#each sections as s (s.kind.key)}
            <KindSection
              {ctx}
              {namespace}
              kind={s.kind}
              scan={s.scan}
              open={isOpen(s.kind.key)}
              live={isLive(s.kind.key)}
              {words}
              ontoggle={() => toggle(s.kind.key)} />
          {/each}
        </div>
      {/if}

      {#if unlisted.length}
        <p class="muted failed">
          Bunting cannot list {unlisted.length === 1 ? 'one kind' : `${unlisted.length} kinds`} in this namespace:
          {#each unlisted as f, i (f.key)}<span class="fk" title={f.error}>{f.label}</span>{i < unlisted.length - 1 ? ', ' : '.'}{/each}
          {unlisted[0].error}
        </p>
      {/if}

      {#snippet failed(e, reset)}
        <div class="state">
          <span class="tone-err"><Icon name="alert" size={15} /></span>
          <span>Bunting cannot show the objects of this namespace. <span class="selectable">{errText(e)}</span></span>
          <button class="btn" disabled={loading} onclick={() => retry(reset)}>Try again</button>
        </div>
      {/snippet}
    </svelte:boundary>
  {/if}
</section>

<style>
  .tools {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-bottom: 10px;
  }
  .filter {
    flex: 0 1 250px;
    min-width: 130px;
  }
  .x {
    display: grid;
    place-items: center;
    color: var(--text-3);
  }
  .sp {
    flex: 1;
  }
  .when {
    color: var(--text-3);
    font-size: var(--fs-sm);
    white-space: nowrap;
  }
  .state {
    display: flex;
    align-items: center;
    gap: 8px;
    color: var(--text-2);
  }
  .kinds {
    overflow: hidden;
  }
  .failed {
    margin: 10px 0 0;
    font-size: var(--fs-sm);
  }
  .fk {
    color: var(--text-2);
  }
</style>
