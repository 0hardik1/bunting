<script lang="ts">
  import { onDestroy, untrack } from 'svelte'
  import Icon from '../components/Icon.svelte'
  import { api } from '../lib/api'
  import { bandGradient } from '../lib/flags'
  import { insights } from '../lib/insights.svelte'
  import { app } from '../lib/state.svelte'
  import type { ClusterRoute } from '../lib/types'
  import Rail from './Rail.svelte'
  import Sidebar from './Sidebar.svelte'
  import ListPage from './ListPage.svelte'
  import DetailPage from './DetailPage.svelte'
  import HealthPage from './HealthPage.svelte'
  import CapacityPage from './CapacityPage.svelte'
  import InsightsPage from './InsightsPage.svelte'

  let { route }: { route: ClusterRoute } = $props()

  let info = $derived(app.clusters[route.ctx])
  let error = $derived(app.connectErrors[route.ctx])
  let flag = $derived(app.flag(route.ctx))
  let prod = $derived(app.isProduction(route.ctx))

  $effect(() => {
    app.ensureConnected(route.ctx)
  })

  // The rail and the sidebar show the critical findings, so the reports
  // arrive here and not only on the Insights page.
  insights.init()
  let ctx = $derived(route.ctx)
  let insightsOn = $derived(app.settings.insights.enabled)
  let connected = $derived(!!info)
  $effect(() => {
    if (!insightsOn || !connected) return
    const name = ctx
    untrack(() => insights.load(name))
  })
  // An auth plugin that can open a browser login runs only for the cluster
  // that the user looks at. The loop must know which one that is.
  $effect(() => {
    if (insightsOn) api.insightsFocus(ctx).catch(() => {})
  })
  onDestroy(() => {
    api.insightsFocus('').catch(() => {})
  })
</script>

<div class="shell" style="--side:{app.settings.sidebarWidth}px">
  <Rail current={route.ctx} />
  <Sidebar {route} {info} />
  <main class="main">
    {#key route.ctx}
      <div class="band" class:prod style="--band:{bandGradient(flag)}" title="{app.displayName(route.ctx)}{prod ? ' (production)' : ''}"></div>
    {/key}
    {#if info}
      {#if route.page === 'list' && route.key}
        {#key route.ctx + route.key}
          <ListPage {route} {info} />
        {/key}
      {:else if route.page === 'detail' && route.key && route.name}
        {#key route.ctx + route.key + route.ns + route.name}
          <DetailPage {route} {info} />
        {/key}
      {:else if route.page === 'capacity'}
        {#key route.ctx}<CapacityPage {route} />{/key}
      {:else if route.page === 'insights' && insightsOn}
        {#key route.ctx}<InsightsPage {route} {info} />{/key}
      {:else}
        {#key route.ctx}<HealthPage {route} {info} />{/key}
      {/if}
    {:else if error}
      <div class="topbar drag"></div>
      <div class="state">
        <Icon name="alert" size={22} />
        <strong>Bunting cannot connect to {app.displayName(route.ctx)}.</strong>
        <p class="selectable">{error}</p>
        <div class="actions no-drag">
          <button class="btn primary" onclick={() => app.reconnect(route.ctx)}>Try again</button>
          <button class="btn" onclick={() => app.goHome()}>Choose another context</button>
        </div>
      </div>
    {:else}
      <div class="topbar drag"></div>
      <div class="state">
        <div class="spinner"></div>
        <span>Connecting to {app.displayName(route.ctx)}</span>
      </div>
    {/if}
  </main>
</div>

<style>
  .shell {
    height: 100%;
    display: grid;
    grid-template-columns: var(--rail) var(--side) minmax(0, 1fr);
  }
  .main {
    position: relative;
    min-width: 0;
    display: flex;
    flex-direction: column;
    background: var(--bg);
    overflow: hidden;
  }
  .band {
    position: absolute;
    top: 0;
    left: 0;
    right: 0;
    height: 3px;
    background: var(--band);
    transform-origin: left;
    animation: raise 420ms var(--ease) both;
    z-index: 5;
    pointer-events: none;
  }
  .band.prod {
    height: 5px;
    background: repeating-linear-gradient(-45deg, var(--err) 0 8px, transparent 8px 16px), var(--band);
  }
  @keyframes raise {
    from {
      transform: scaleX(0);
    }
    to {
      transform: scaleX(1);
    }
  }
  .topbar {
    height: var(--titlebar);
    flex: none;
  }
  .state {
    flex: 1;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 10px;
    padding: 24px;
    color: var(--text-2);
    text-align: center;
  }
  .state strong {
    color: var(--text);
    font-size: var(--fs-lg);
    font-weight: 560;
  }
  .state p {
    max-width: 560px;
    margin: 0;
    color: var(--text-2);
  }
  .actions {
    display: flex;
    gap: 8px;
    margin-top: 8px;
  }
</style>
