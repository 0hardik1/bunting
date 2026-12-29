<script lang="ts">
  import Flag from '../components/Flag.svelte'
  import Icon from '../components/Icon.svelte'
  import ContextSwitcher from '../components/ContextSwitcher.svelte'
  import { insights } from '../lib/insights.svelte'
  import { app } from '../lib/state.svelte'
  import type { ClusterInfo, ClusterRoute, Kind } from '../lib/types'

  let { route, info }: { route: ClusterRoute; info: ClusterInfo | undefined } = $props()

  const SECTION_ICONS: Record<string, string> = {
    Cluster: 'cluster',
    Workloads: 'workloads',
    Networking: 'network',
    Configuration: 'sliders',
    Storage: 'storage',
    'Access control': 'shield',
    Administration: 'wrench',
  }
  const BUILTIN = Object.keys(SECTION_ICONS)

  let sections = $derived.by(() => {
    const kinds = info?.kinds ?? []
    const builtin = BUILTIN.map((s) => ({ name: s, kinds: kinds.filter((k) => !k.custom && k.section === s) })).filter(
      (s) => s.kinds.length,
    )
    const groups = new Map<string, Kind[]>()
    for (const k of kinds.filter((k) => k.custom)) {
      if (!groups.has(k.section)) groups.set(k.section, [])
      groups.get(k.section)!.push(k)
    }
    const custom = [...groups.entries()].sort((a, b) => a[0].localeCompare(b[0])).map(([name, kinds]) => ({ name, kinds }))
    return { builtin, custom }
  })

  function isCollapsed(name: string, dflt = false): boolean {
    const v = app.settings.collapsed[name]
    return v === undefined ? dflt : v
  }

  function toggle(name: string, dflt = false) {
    app.settings.collapsed[name] = !isCollapsed(name, dflt)
    app.saveSettings()
  }

  function activeKey(): string | undefined {
    return route.page === 'list' || route.page === 'detail' ? route.key : undefined
  }

  let insightsOn = $derived(app.settings.insights.enabled)
  let critical = $derived(insightsOn ? insights.critical(route.ctx) : 0)

  // Resize the sidebar by dragging its edge.
  let dragging = $state(false)
  function startResize(e: PointerEvent) {
    dragging = true
    const startX = e.clientX
    const startW = app.settings.sidebarWidth
    const move = (ev: PointerEvent) => {
      app.settings.sidebarWidth = Math.min(420, Math.max(180, startW + ev.clientX - startX))
    }
    const up = () => {
      dragging = false
      window.removeEventListener('pointermove', move)
      window.removeEventListener('pointerup', up)
      app.saveSettings()
    }
    window.addEventListener('pointermove', move)
    window.addEventListener('pointerup', up)
  }
</script>

<aside class="side">
  <div class="top drag">
    <div class="navbtns no-drag">
      <button class="icon-btn" title="Back (⌘[)" disabled={!app.backStack.length} onclick={() => app.back()}><Icon name="arrow-left" /></button>
      <button class="icon-btn" title="Forward (⌘])" disabled={!app.fwdStack.length} onclick={() => app.forward()}><Icon name="arrow-right" /></button>
    </div>
  </div>

  <div class="head">
    <button class="switch" class:open={app.switcherOpen} title="Switch context (⌘E)" onclick={() => (app.switcherOpen = !app.switcherOpen)}>
      {#key route.ctx}
        <span class="raise"><Flag spec={app.flag(route.ctx)} size={22} production={app.isProduction(route.ctx)} /></span>
      {/key}
      <span class="sw-text">
        <span class="sw-name">{app.displayName(route.ctx)}</span>
        <span class="sw-sub">{info ? info.version : app.connecting[route.ctx] ? 'Connecting' : ''}</span>
      </span>
      <Icon name="chevron-down" size={14} />
    </button>
    {#if app.switcherOpen}
      <ContextSwitcher current={route.ctx} onclose={() => (app.switcherOpen = false)} />
    {/if}
    <button class="jump" onclick={() => (app.paletteOpen = true)}>
      <Icon name="search" size={14} />
      <span>Jump to</span>
      <span class="kbd">⌘K</span>
    </button>
  </div>

  <nav class="nav">
    <div class="sec">
      <button class="sec-h" onclick={() => toggle('Overview')}>
        <Icon name="pulse" size={14} /><span>Overview</span>
        <span class="chev" class:closed={isCollapsed('Overview')}><Icon name="chevron-down" size={12} /></span>
      </button>
      {#if !isCollapsed('Overview')}
        <div class="items">
          {#if insightsOn}
            <button
              class="item with-count"
              class:active={route.page === 'insights'}
              title={critical ? `${critical} critical ${critical === 1 ? 'finding' : 'findings'}` : ''}
              onclick={() => app.navigate({ view: 'cluster', ctx: route.ctx, page: 'insights' })}
              ><span>Insights</span>{#if critical}<span class="crit">{critical}</span>{/if}</button>
          {/if}
          <button
            class="item"
            class:active={route.page === 'health' || (route.page === 'insights' && !insightsOn)}
            onclick={() => app.navigate({ view: 'cluster', ctx: route.ctx, page: 'health' })}>Health</button>
          <button
            class="item"
            class:active={route.page === 'capacity'}
            onclick={() => app.navigate({ view: 'cluster', ctx: route.ctx, page: 'capacity' })}>Capacity</button>
        </div>
      {/if}
    </div>

    {#each sections.builtin as s (s.name)}
      <div class="sec">
        <button class="sec-h" onclick={() => toggle(s.name)}>
          <Icon name={SECTION_ICONS[s.name]} size={14} /><span>{s.name}</span>
          <span class="chev" class:closed={isCollapsed(s.name)}><Icon name="chevron-down" size={12} /></span>
        </button>
        {#if !isCollapsed(s.name)}
          <div class="items">
            {#each s.kinds as k (k.key)}
              <button class="item" class:active={activeKey() === k.key} title={k.key} onclick={() => app.openList(route.ctx, k.key)}>
                {k.label}
              </button>
            {/each}
          </div>
        {/if}
      </div>
    {/each}

    {#if sections.custom.length}
      <div class="sec">
        <button class="sec-h" onclick={() => toggle('Custom resources')}>
          <Icon name="puzzle" size={14} /><span>Custom resources</span>
          <span class="count">{sections.custom.reduce((n, g) => n + g.kinds.length, 0)}</span>
          <span class="chev" class:closed={isCollapsed('Custom resources')}><Icon name="chevron-down" size={12} /></span>
        </button>
        {#if !isCollapsed('Custom resources')}
          {#each sections.custom as g (g.name)}
            <button class="grp" onclick={() => toggle('crd:' + g.name, true)} title={g.name}>
              <span class="chev sm" class:closed={isCollapsed('crd:' + g.name, true)}><Icon name="chevron-down" size={11} /></span>
              <span class="grp-name">{g.name}</span>
              <span class="count">{g.kinds.length}</span>
            </button>
            {#if !isCollapsed('crd:' + g.name, true) || g.kinds.some((k) => k.key === activeKey())}
              <div class="items deep">
                {#each g.kinds as k (k.key)}
                  <button class="item" class:active={activeKey() === k.key} title={k.key} onclick={() => app.openList(route.ctx, k.key)}>
                    {k.label}
                  </button>
                {/each}
              </div>
            {/if}
          {/each}
        {/if}
      </div>
    {/if}
    {#if info?.discoveryWarning}
      <p class="warn-note" title={info.discoveryWarning}><Icon name="alert" size={13} /> Some API groups did not answer.</p>
    {/if}
  </nav>
  <div class="resizer" class:dragging onpointerdown={startResize} role="separator" aria-orientation="vertical"></div>
</aside>

<style>
  .side {
    position: relative;
    display: flex;
    flex-direction: column;
    min-height: 0;
    background: var(--bg-side);
    border-right: 1px solid var(--line-soft);
  }
  .top {
    height: var(--titlebar);
    flex: none;
    display: flex;
    align-items: center;
    justify-content: flex-end;
    padding: 0 10px;
  }
  .navbtns {
    display: flex;
    gap: 2px;
  }
  .head {
    position: relative;
    padding: 0 10px 8px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .switch {
    display: flex;
    align-items: center;
    gap: 10px;
    width: 100%;
    padding: 8px 9px;
    border-radius: 9px;
    background: var(--surface);
    border: 1px solid var(--line);
    text-align: left;
  }
  .switch:hover,
  .switch.open {
    background: var(--surface-2);
  }
  .raise {
    display: inline-flex;
    animation: lift 380ms var(--ease) both;
  }
  @keyframes lift {
    from {
      transform: translateY(5px);
      opacity: 0;
    }
  }
  .sw-text {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    line-height: 1.25;
  }
  .sw-name {
    font-weight: 600;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .sw-sub {
    color: var(--text-3);
    font-size: var(--fs-xs);
  }
  .jump {
    display: flex;
    align-items: center;
    gap: 7px;
    height: 28px;
    padding: 0 8px;
    border-radius: var(--r-md);
    color: var(--text-3);
    border: 1px solid var(--line-soft);
  }
  .jump:hover {
    background: var(--hover);
    color: var(--text-2);
  }
  .jump span:first-of-type {
    flex: 1;
    text-align: left;
  }
  .nav {
    flex: 1;
    overflow-y: auto;
    padding: 4px 8px 20px;
  }
  .sec {
    margin-top: 6px;
  }
  .sec-h {
    display: flex;
    align-items: center;
    gap: 7px;
    width: 100%;
    height: 26px;
    padding: 0 6px;
    border-radius: var(--r-sm);
    color: var(--text-3);
    font-size: var(--fs-sm);
    font-weight: 500;
  }
  .sec-h:hover {
    color: var(--text-2);
  }
  .sec-h span:nth-of-type(1) {
    flex: 1;
    text-align: left;
  }
  .chev {
    display: inline-flex;
    transition: transform 140ms var(--ease);
    opacity: 0.7;
  }
  .chev.closed {
    transform: rotate(-90deg);
  }
  .count {
    color: var(--text-3);
    font-size: var(--fs-xs);
    font-variant-numeric: tabular-nums;
  }
  .items {
    display: flex;
    flex-direction: column;
    margin: 1px 0 4px 13px;
    padding-left: 8px;
    border-left: 1px solid var(--line-soft);
  }
  .items.deep {
    margin-left: 22px;
  }
  .item {
    text-align: left;
    height: 27px;
    padding: 0 8px;
    border-radius: var(--r-sm);
    color: var(--text);
    opacity: 0.86;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .item:hover {
    background: var(--hover);
    opacity: 1;
  }
  .item.with-count {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }
  .crit {
    padding: 0 6px;
    border-radius: 9px;
    background: var(--err-bg);
    color: var(--err);
    font-size: var(--fs-xs);
    font-weight: 600;
    font-variant-numeric: tabular-nums;
    line-height: 17px;
  }
  .item.active {
    background: var(--surface-2);
    opacity: 1;
    font-weight: 560;
  }
  .grp {
    display: flex;
    align-items: center;
    gap: 6px;
    width: 100%;
    height: 25px;
    padding: 0 6px 0 16px;
    border-radius: var(--r-sm);
    color: var(--text-2);
    font-size: var(--fs-sm);
  }
  .grp:hover {
    background: var(--hover);
  }
  .grp-name {
    flex: 1;
    text-align: left;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .warn-note {
    display: flex;
    gap: 6px;
    align-items: center;
    margin: 14px 8px 0;
    color: var(--warn);
    font-size: var(--fs-xs);
  }
  .resizer {
    position: absolute;
    top: 0;
    bottom: 0;
    right: -3px;
    width: 6px;
    cursor: col-resize;
    z-index: 3;
  }
  .resizer:hover,
  .resizer.dragging {
    background: linear-gradient(90deg, transparent 2px, var(--accent) 2px 4px, transparent 4px);
  }
</style>
