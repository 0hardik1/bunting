<script lang="ts" module>
  import type { SearchItem } from '../lib/types'

  // The search index of each context, with the names in lower case. It
  // stays while the app runs, so the palette shows results at once when it
  // opens again. Each open reads the index again in the background.
  interface Index {
    items: SearchItem[]
    lower: string[]
  }
  const indexes = new Map<string, Index>()
  const NO_INDEX: Index = { items: [], lower: [] }
</script>

<script lang="ts">
  import { tick } from 'svelte'
  import Flag from './Flag.svelte'
  import Icon from './Icon.svelte'
  import { api } from '../lib/api'
  import { insights } from '../lib/insights.svelte'
  import { app } from '../lib/state.svelte'
  import type { Kind } from '../lib/types'

  let q = $state('')
  let sel = $state(0)
  let input: HTMLInputElement | undefined = $state()
  let listEl: HTMLDivElement | undefined = $state()
  const ctx = app.currentCtx
  let index = $state.raw<Index>((ctx && indexes.get(ctx)) || NO_INDEX)
  let indexing = $state(false)
  let kinds = $derived<Kind[]>(ctx ? (app.clusters[ctx]?.kinds ?? []) : [])

  $effect(() => {
    input?.focus()
  })

  $effect(() => {
    if (!ctx || !app.clusters[ctx]) return
    indexing = true
    api
      .searchIndex(ctx)
      .then((r) => {
        index = { items: r, lower: r.map((it) => it.name.toLowerCase()) }
        indexes.set(ctx, index)
      })
      .catch(() => {})
      .finally(() => (indexing = false))
  })

  type Item =
    | { type: 'context'; id: string; name: string; score: number }
    | { type: 'kind'; id: string; kind: Kind; score: number }
    | { type: 'object'; id: string; item: SearchItem; kind?: Kind; score: number }
    | { type: 'action'; id: string; label: string; hint?: string; icon: string; run: () => void; score: number }

  function score(text: string, t: string): number {
    return scoreLower(text.toLowerCase(), t)
  }

  // s and t are in lower case.
  function scoreLower(s: string, t: string): number {
    if (!t) return 1
    if (s === t) return 120
    if (s.startsWith(t)) return 100 - Math.min(20, s.length - t.length) / 2
    const i = s.indexOf(t)
    if (i > 0 && /[-_./: ]/.test(s[i - 1])) return 80
    if (i >= 0) return 60
    // Letters in order, for typos and initials.
    let j = 0
    for (let k = 0; k < s.length && j < t.length; k++) if (s.charCodeAt(k) === t.charCodeAt(j)) j++
    return j === t.length ? 20 : 0
  }

  // The best objects for a term: at most max of them, the highest score
  // first, then by name. The index can have 100,000 objects and this runs
  // for each key that the user presses, so it makes no objects and no
  // strings for the objects that do not match, and it does not sort them
  // all: it keeps a short sorted list.
  const MAX_OBJECTS = 40
  function bestObjects(ix: Index, term: string, kindKey: string | undefined, max: number): { i: number; score: number }[] {
    const { items, lower } = ix
    const best: { i: number; score: number }[] = []
    const before = (sa: number, ia: number, sb: number, ib: number) => sa > sb || (sa === sb && (lower[ia] < lower[ib] || (lower[ia] === lower[ib] && ia < ib)))
    for (let i = 0; i < items.length; i++) {
      if (kindKey !== undefined && items[i].key !== kindKey) continue
      const sc = scoreLower(lower[i], term)
      if (sc <= 0) continue
      if (best.length === max) {
        const w = best[max - 1]
        if (!before(sc, i, w.score, w.i)) continue
      }
      let lo = 0
      let hi = best.length
      while (lo < hi) {
        const mid = (lo + hi) >> 1
        if (before(sc, i, best[mid].score, best[mid].i)) hi = mid
        else lo = mid + 1
      }
      best.splice(lo, 0, { i, score: sc })
      if (best.length > max) best.pop()
    }
    // Loose letter-order matches only help when nothing contains the term.
    return best.length && best[0].score >= 60 ? best.filter((b) => b.score >= 60) : best
  }

  function kindMatch(k: Kind, t: string): number {
    if (k.shortNames.includes(t) || k.resource === t || k.kind.toLowerCase() === t) return 130
    return Math.max(score(k.label, t), score(k.resource, t) - 5)
  }

  function insightActions(ctx: string): Item[] {
    if (!app.settings.insights.enabled) return []
    const go = () => app.navigate({ view: 'cluster', ctx, page: 'insights' })
    const a: Item[] = [
      { type: 'action', id: 'a:insights', label: 'Go to insights', icon: 'bulb', run: go, score: 0 },
      {
        type: 'action',
        id: 'a:checks',
        label: 'Run the checks now',
        icon: 'refresh',
        // The result is on the Insights page.
        run: () => {
          api.runInsights(ctx).catch(() => {})
          go()
        },
        score: 0,
      },
    ]
    if (insights.aiOn(ctx)) {
      a.push({
        type: 'action',
        id: 'a:ask',
        label: 'Ask about this cluster',
        icon: 'chat',
        run: () => {
          insights.chatOpen = true
          go()
          insights.chatFocus++
        },
        score: 0,
      })
    }
    return a
  }

  const actions = (): Item[] => {
    const a: Item[] = [
      { type: 'action', id: 'a:home', label: 'Show all contexts', hint: '⌘0', icon: 'grid', run: () => app.goHome(), score: 0 },
      { type: 'action', id: 'a:settings', label: 'Open settings', hint: '⌘,', icon: 'gear', run: () => (app.settingsOpen = true), score: 0 },
      {
        type: 'action',
        id: 'a:theme',
        label: app.theme === 'dark' ? 'Use light appearance' : 'Use dark appearance',
        icon: app.theme === 'dark' ? 'sun' : 'moon',
        run: () => {
          app.settings.theme = app.theme === 'dark' ? 'light' : 'dark'
          app.saveSettings()
        },
        score: 0,
      },
      { type: 'action', id: 'a:reload', label: 'Read kubeconfig files again', icon: 'refresh', run: () => app.loadContexts(), score: 0 },
    ]
    if (ctx) {
      a.unshift(
        ...insightActions(ctx),
        { type: 'action', id: 'a:health', label: 'Go to health', icon: 'pulse', run: () => app.navigate({ view: 'cluster', ctx, page: 'health' }), score: 0 },
        { type: 'action', id: 'a:capacity', label: 'Go to capacity', icon: 'gauge', run: () => app.navigate({ view: 'cluster', ctx, page: 'capacity' }), score: 0 },
        { type: 'action', id: 'a:reconnect', label: `Reconnect to ${app.displayName(ctx)}`, hint: 'reads API resources again', icon: 'refresh', run: () => app.reconnect(ctx), score: 0 },
      )
    }
    return a
  }

  let groups = $derived.by(() => {
    const raw = q.trim().toLowerCase()
    const tokens = raw.split(/\s+/).filter(Boolean)
    const t = raw
    // "po tls" searches pods named like tls; "svc" lists services.
    let kindFilter: Kind | undefined
    let objTerm = t
    if (tokens.length > 1) {
      kindFilter = kinds.find((k) => k.shortNames.includes(tokens[0]) || k.resource === tokens[0] || k.kind.toLowerCase() === tokens[0])
      if (kindFilter) objTerm = tokens.slice(1).join(' ')
    }

    const contexts: Item[] = app.contexts
      .map((c) => ({ type: 'context' as const, id: 'c:' + c.name, name: c.name, score: Math.max(score(c.name, t), score(app.displayName(c.name), t)) }))
      .filter((x) => x.score > 0)
      .sort((a, b) => b.score - a.score)
      .slice(0, t ? 5 : 6)

    const ks: Item[] = kindFilter
      ? []
      : kinds
          .map((k) => ({ type: 'kind' as const, id: 'k:' + k.key, kind: k, score: t ? kindMatch(k, t) : 0 }))
          .filter((x) => x.score > 0)
          .sort((a, b) => b.score - a.score)
          .slice(0, 6)

    const byKey = new Map(kinds.map((k) => [k.key, k]))
    let objs: Item[] = []
    if (objTerm || kindFilter) {
      objs = bestObjects(index, objTerm, kindFilter?.key, MAX_OBJECTS).map(({ i, score }) => {
        const it = index.items[i]
        return { type: 'object' as const, id: `o:${it.key}/${it.namespace}/${it.name}`, item: it, kind: byKey.get(it.key), score }
      })
    }

    const acts = actions()
      .map((a) => ({ ...a, score: t ? score((a as any).label, t) : 1 }))
      .filter((a) => a.score > 0)
      .slice(0, t ? 4 : 10)

    const out: { title: string; items: Item[] }[] = []
    if (!t) {
      if (contexts.length) out.push({ title: 'Switch context', items: contexts })
      out.push({ title: 'Actions', items: acts })
      return out
    }
    const best = (items: Item[]) => items[0]?.score ?? 0
    const sections = [
      { title: 'Resource kinds', items: ks },
      { title: kindFilter ? kindFilter.label : 'Objects', items: objs },
      { title: 'Switch context', items: contexts },
      { title: 'Actions', items: acts },
    ].filter((s) => s.items.length)
    sections.sort((a, b) => best(b.items) - best(a.items))
    return sections
  })

  let flat = $derived(groups.flatMap((g) => g.items))

  $effect(() => {
    q
    sel = 0
  })

  function run(it: Item) {
    app.paletteOpen = false
    if (it.type === 'context') app.openContext(it.name)
    else if (it.type === 'kind' && ctx) app.openList(ctx, it.kind.key)
    else if (it.type === 'object' && ctx) app.openObject(ctx, it.item.key, it.item.namespace, it.item.name)
    else if (it.type === 'action') it.run()
  }

  async function onKey(e: KeyboardEvent) {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault()
      if (!flat.length) return
      sel = (sel + (e.key === 'ArrowDown' ? 1 : -1) + flat.length) % flat.length
      await tick()
      listEl?.querySelector('.it.sel')?.scrollIntoView({ block: 'nearest' })
    } else if (e.key === 'Enter') {
      e.preventDefault()
      if (flat[sel]) run(flat[sel])
    } else if (e.key === 'Escape') {
      e.preventDefault()
      app.paletteOpen = false
    }
  }

  const KIND_ICON: Record<string, string> = {
    Workloads: 'workloads',
    Networking: 'network',
    Configuration: 'sliders',
    Storage: 'storage',
    'Access control': 'shield',
    Cluster: 'cluster',
    Administration: 'wrench',
  }
</script>

<div class="scrim" role="presentation" onclick={() => (app.paletteOpen = false)}></div>
<div class="pal" role="dialog" aria-label="Search">
  <label class="inp">
    <Icon name="search" size={18} />
    <input
      bind:this={input}
      bind:value={q}
      onkeydown={onKey}
      placeholder={ctx ? 'Search objects, kinds and contexts. Try “po nginx” or “svc”.' : 'Search contexts and actions'}
      spellcheck="false"
      autocomplete="off" />
    {#if indexing}<span class="spinner"></span>{/if}
  </label>
  <div class="list" bind:this={listEl}>
    {#each groups as g (g.title)}
      <div class="gt">{g.title}</div>
      {#each g.items as it (it.id)}
        {@const i = flat.indexOf(it)}
        <button class="it" class:sel={i === sel} onmousemove={() => (sel = i)} onclick={() => run(it)}>
          {#if it.type === 'context'}
            <Flag spec={app.flag(it.name)} size={18} production={app.isProduction(it.name)} />
            <span class="lbl">{app.displayName(it.name)}</span>
            {#if it.name === ctx}<span class="hint">current</span>{/if}
          {:else if it.type === 'kind'}
            <span class="ico"><Icon name={it.kind.custom ? 'puzzle' : (KIND_ICON[it.kind.section] ?? 'layers')} size={15} /></span>
            <span class="lbl">{it.kind.label}</span>
            <span class="hint mono">{it.kind.shortNames[0] ?? it.kind.resource}</span>
          {:else if it.type === 'object'}
            <span class="ico"><Icon name="box" size={15} /></span>
            <span class="lbl">{it.item.name}</span>
            <span class="hint">{it.kind?.kind ?? it.item.key}{it.item.namespace ? ` in ${it.item.namespace}` : ''}</span>
          {:else}
            <span class="ico"><Icon name={it.icon} size={15} /></span>
            <span class="lbl">{it.label}</span>
            {#if it.hint}<span class="hint">{it.hint}</span>{/if}
          {/if}
        </button>
      {/each}
    {:else}
      <div class="none">{indexing ? 'Reading object names' : `Nothing matches “${q}”.`}</div>
    {/each}
  </div>
  <div class="foot">
    <span><span class="kbd">↑↓</span> move</span>
    <span><span class="kbd">↵</span> open</span>
    <span><span class="kbd">esc</span> close</span>
    {#if ctx}<span class="right">Searching {app.displayName(ctx)}</span>{/if}
  </div>
</div>

<style>
  .scrim {
    position: fixed;
    inset: 0;
    background: var(--scrim);
    z-index: 60;
    animation: fade 120ms ease-out;
  }
  @keyframes fade {
    from {
      opacity: 0;
    }
  }
  .pal {
    position: fixed;
    top: 12vh;
    left: 50%;
    width: min(660px, calc(100vw - 40px));
    transform: translateX(-50%);
    display: flex;
    flex-direction: column;
    max-height: 70vh;
    background: var(--surface);
    border-radius: 14px;
    box-shadow: var(--shadow-pop);
    z-index: 61;
    overflow: hidden;
    --flag-ring: var(--surface);
    animation: pop 140ms var(--ease);
  }
  @keyframes pop {
    from {
      opacity: 0;
      transform: translateX(-50%) scale(0.98);
    }
  }
  .inp {
    display: flex;
    align-items: center;
    gap: 12px;
    height: 54px;
    padding: 0 18px;
    border-bottom: 1px solid var(--line-soft);
    color: var(--text-3);
  }
  .inp input {
    flex: 1;
    border: 0;
    background: none;
    outline: none;
    font-size: var(--fs-lg);
    color: var(--text);
    user-select: text;
    -webkit-user-select: text;
  }
  .inp input:focus-visible {
    box-shadow: none;
  }
  .list {
    overflow-y: auto;
    padding: 6px 8px 8px;
  }
  .gt {
    padding: 10px 10px 4px;
    color: var(--text-3);
    font-size: var(--fs-sm);
    font-weight: 500;
  }
  .it {
    display: flex;
    align-items: center;
    gap: 11px;
    width: 100%;
    height: 36px;
    padding: 0 10px;
    border-radius: 8px;
    text-align: left;
  }
  .it.sel {
    background: var(--hover-2);
  }
  .ico {
    display: grid;
    place-items: center;
    width: 18px;
    color: var(--text-2);
  }
  .lbl {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .hint {
    color: var(--text-3);
    font-size: var(--fs-sm);
    white-space: nowrap;
  }
  .hint.mono {
    font-size: 11px;
  }
  /* --text-3 has too little contrast on the selected row of this panel:
     4.05:1 in the dark theme. */
  .it.sel .hint {
    color: var(--text-2);
  }
  .none {
    padding: 20px 12px;
    color: var(--text-3);
  }
  .foot {
    display: flex;
    gap: 16px;
    padding: 9px 16px;
    border-top: 1px solid var(--line-soft);
    color: var(--text-3);
    font-size: var(--fs-sm);
  }
  .foot span {
    display: inline-flex;
    align-items: center;
    gap: 5px;
  }
  .right {
    margin-left: auto;
  }
</style>
