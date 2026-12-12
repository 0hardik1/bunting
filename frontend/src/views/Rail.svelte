<script lang="ts">
  import Flag from '../components/Flag.svelte'
  import Icon from '../components/Icon.svelte'
  import { app } from '../lib/state.svelte'

  let { current }: { current: string } = $props()

  // The rail lists recent contexts. The current one stays in the list even
  // when it is old, so the active marker is always visible.
  let items = $derived.by(() => {
    const known = new Set(app.contexts.map((c) => c.name))
    const r = app.settings.recent.filter((n) => known.has(n)).slice(0, 9)
    if (!r.includes(current)) r.unshift(current)
    return r
  })

  function tone(name: string): string {
    const p = app.probes[name]
    if (app.clusters[name]) return 'ok'
    if (!p || p === 'checking') return ''
    return p.reachable ? '' : 'down'
  }
</script>

<nav class="rail" aria-label="Contexts">
  <div class="top drag"></div>
  <button class="home-btn" title="All contexts (⌘0)" onclick={() => app.goHome()}>
    <Icon name="grid" size={18} />
  </button>
  <div class="sep"></div>
  <div class="flags">
    {#each items as name, i (name)}
      <button
        class="item {tone(name)}"
        class:active={name === current}
        title="{app.displayName(name)}{i < 9 ? `  ⌘${app.settings.recent.indexOf(name) + 1}` : ''}"
        onclick={() => app.openContext(name)}>
        <Flag spec={app.flag(name)} size={30} production={app.isProduction(name)} />
        {#if app.connecting[name]}<span class="busy"></span>{/if}
      </button>
    {/each}
  </div>
  <div class="bottom">
    <button class="icon-btn" title="Search (⌘K)" onclick={() => (app.paletteOpen = true)}><Icon name="search" size={17} /></button>
    <button class="icon-btn" title="Settings (⌘,)" onclick={() => (app.settingsOpen = true)}><Icon name="gear" size={17} /></button>
  </div>
</nav>

<style>
  /* The window controls of macOS are wider than the rail: the last one is
     above the sidebar. The top of the rail has the color of the sidebar, so
     that all three controls are on one surface. The dark panel of the rail
     and its border start below the title bar. */
  .rail {
    position: relative;
    isolation: isolate;
    display: flex;
    flex-direction: column;
    align-items: center;
    background: var(--bg-side);
    --flag-ring: var(--bg-rail);
    min-height: 0;
  }
  .rail::before {
    content: '';
    position: absolute;
    inset: var(--titlebar) 0 0 0;
    z-index: -1;
    background: var(--bg-rail);
    border-right: 1px solid var(--line-soft);
    border-top-right-radius: 10px;
  }
  .top {
    height: var(--titlebar);
    width: 100%;
    flex: none;
  }
  .home-btn {
    display: grid;
    place-items: center;
    width: 36px;
    height: 36px;
    margin-top: 8px;
    border-radius: 9px;
    color: var(--text-2);
  }
  .home-btn:hover {
    background: var(--hover-2);
    color: var(--text);
  }
  .sep {
    width: 22px;
    height: 1px;
    background: var(--line);
    margin: 10px 0;
    flex: none;
  }
  .flags {
    flex: 1;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 10px;
    overflow-y: auto;
    overflow-x: hidden;
    width: 100%;
    padding: 2px 0 8px;
    scrollbar-width: none;
  }
  .flags::-webkit-scrollbar {
    display: none;
  }
  .item {
    position: relative;
    display: grid;
    place-items: center;
    width: 40px;
    height: 40px;
    border-radius: 10px;
    opacity: 0.72;
    transition: opacity 120ms, transform 120ms var(--ease);
  }
  .item:hover {
    opacity: 1;
  }
  .item.down {
    opacity: 0.4;
  }
  .item.active {
    opacity: 1;
    background: var(--hover-2);
  }
  .item.active::before {
    content: '';
    position: absolute;
    left: -9px;
    top: 9px;
    bottom: 9px;
    width: 3px;
    border-radius: 0 3px 3px 0;
    background: var(--text);
  }
  .item:active {
    transform: scale(0.94);
  }
  .busy {
    position: absolute;
    inset: 3px;
    border-radius: 8px;
    border: 2px solid transparent;
    border-top-color: var(--text);
    animation: spin 0.8s linear infinite;
  }
  .bottom {
    display: flex;
    flex-direction: column;
    gap: 4px;
    padding: 10px 0 14px;
  }
</style>
