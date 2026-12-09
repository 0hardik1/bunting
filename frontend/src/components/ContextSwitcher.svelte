<script lang="ts">
  import { tick } from 'svelte'
  import Flag from './Flag.svelte'
  import Icon from './Icon.svelte'
  import { app } from '../lib/state.svelte'

  let { current, onclose }: { current: string; onclose: () => void } = $props()

  let q = $state('')
  let sel = $state(0)
  let input: HTMLInputElement | undefined = $state()
  let listEl: HTMLDivElement | undefined = $state()

  $effect(() => {
    input?.focus()
  })

  // Recent contexts first, then the rest in alphabetical order.
  let items = $derived.by(() => {
    const names = app.contexts.map((c) => c.name)
    const recent = app.settings.recent.filter((n) => names.includes(n))
    const rest = names.filter((n) => !recent.includes(n)).sort()
    const all = [...recent, ...rest]
    const t = q.toLowerCase().trim()
    if (!t) return all
    return all.filter((n) => n.toLowerCase().includes(t) || app.displayName(n).toLowerCase().includes(t))
  })

  $effect(() => {
    q
    sel = 0
  })

  function pick(name: string) {
    onclose()
    if (name !== current) app.openContext(name)
  }

  async function onKey(e: KeyboardEvent) {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault()
      if (!items.length) return
      sel = (sel + (e.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length
      await tick()
      listEl?.querySelector('.opt.sel')?.scrollIntoView({ block: 'nearest' })
    } else if (e.key === 'Enter') {
      e.preventDefault()
      if (items[sel]) pick(items[sel])
    } else if (e.key === 'Escape') {
      e.preventDefault()
      e.stopPropagation()
      onclose()
    }
  }

  function status(name: string): string {
    const p = app.probes[name]
    if (app.clusters[name]) return 'ok'
    if (!p || p === 'checking') return 'pulse'
    return p.reachable ? 'ok' : 'hollow'
  }
</script>

<div class="scrim" role="presentation" onclick={onclose}></div>
<div class="pop" role="dialog" aria-label="Switch context">
  <label class="field search">
    <Icon name="search" size={14} />
    <input bind:this={input} bind:value={q} onkeydown={onKey} placeholder="Switch to context" spellcheck="false" />
  </label>
  <div class="list" bind:this={listEl}>
    {#each items as name, i (name)}
      {@const idx = app.settings.recent.indexOf(name)}
      <button class="opt" class:sel={i === sel} class:cur={name === current} onmousemove={() => (sel = i)} onclick={() => pick(name)}>
        <Flag spec={app.flag(name)} size={20} production={app.isProduction(name)} />
        <span class="nm">{app.displayName(name)}</span>
        <span class="dot {status(name)}"></span>
        {#if idx >= 0 && idx < 9}<span class="kbd">⌘{idx + 1}</span>{:else}<span class="kbd ghost"></span>{/if}
      </button>
    {:else}
      <div class="none">No context matches.</div>
    {/each}
  </div>
  <button class="all" onclick={() => { onclose(); app.goHome() }}>
    <Icon name="grid" size={14} /> All contexts <span class="kbd">⌘0</span>
  </button>
</div>

<style>
  .scrim {
    position: fixed;
    inset: 0;
    z-index: 40;
  }
  .pop {
    position: absolute;
    top: 50px;
    left: 10px;
    width: 300px;
    max-height: 440px;
    display: flex;
    flex-direction: column;
    background: var(--surface);
    border-radius: 11px;
    box-shadow: var(--shadow-pop);
    z-index: 41;
    overflow: hidden;
    --flag-ring: var(--surface);
    animation: drop 140ms var(--ease);
  }
  @keyframes drop {
    from {
      opacity: 0;
      transform: translateY(-4px);
    }
  }
  .search {
    margin: 8px;
    background: var(--bg);
  }
  .list {
    flex: 1;
    overflow-y: auto;
    padding: 0 6px 6px;
  }
  .opt {
    display: flex;
    align-items: center;
    gap: 10px;
    width: 100%;
    height: 34px;
    padding: 0 8px;
    border-radius: 7px;
    text-align: left;
  }
  .opt.sel {
    background: var(--hover-2);
  }
  .opt.cur .nm {
    font-weight: 600;
  }
  .nm {
    flex: 1;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .kbd.ghost {
    visibility: hidden;
    width: 26px;
  }
  .none {
    padding: 14px;
    color: var(--text-3);
  }
  .all {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 10px 14px;
    border-top: 1px solid var(--line-soft);
    color: var(--text-2);
    text-align: left;
  }
  .all:hover {
    background: var(--hover);
    color: var(--text);
  }
  .all .kbd {
    margin-left: auto;
  }
</style>
