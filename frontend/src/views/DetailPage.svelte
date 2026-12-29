<script lang="ts">
  import Icon from '../components/Icon.svelte'
  import YamlView from '../components/YamlView.svelte'
  import LogView from '../components/LogView.svelte'
  import EventsTable from '../components/EventsTable.svelte'
  import Overview from '../components/detail/Overview.svelte'
  import { acquire, release, type LiveTable } from '../lib/livetable.svelte'
  import { age } from '../lib/format'
  import { copyText } from '../lib/api'
  import { insights } from '../lib/insights.svelte'
  import { LOG_WORKLOADS } from '../lib/logsources'
  import { app } from '../lib/state.svelte'
  import type { ClusterInfo, ClusterRoute } from '../lib/types'

  let { route, info }: { route: ClusterRoute; info: ClusterInfo } = $props()

  let kind = $derived(info.kinds.find((k) => k.key === route.key))
  let tab = $derived(route.tab ?? 'overview')
  let reveal = $state(false)

  let table = $state<LiveTable | null>(null)
  $effect(() => {
    if (!kind) return
    const t = acquire({
      context: route.ctx,
      key: kind.key,
      namespace: kind.namespaced ? route.ns : '',
      fieldSelector: `metadata.name=${route.name}`,
      includeObject: true,
      yaml: true,
      reveal,
    })
    table = t
    return () => release(t)
  })

  let row = $derived(table?.rows[0])
  let obj = $derived(row?.object)

  // Events about this object.
  let evTable = $state<LiveTable | null>(null)
  $effect(() => {
    if (!kind || !row || kind.key === 'events') return
    const fs = kind.namespaced
      ? `involvedObject.uid=${row.uid}`
      : `involvedObject.kind=${kind.kind},involvedObject.name=${route.name}`
    const t = acquire({ context: route.ctx, key: 'events', namespace: kind.namespaced ? route.ns : '', fieldSelector: fs, includeObject: true })
    evTable = t
    return () => release(t)
  })
  let warnCount = $derived(evTable?.rows.filter((r) => r.object?.type === 'Warning').length ?? 0)

  let isPod = $derived(kind?.key === 'pods')
  // A workload shows the logs of all its pods together.
  let isWorkload = $derived(LOG_WORKLOADS.includes(kind?.key ?? ''))
  let tabs = $derived([
    { id: 'overview', label: 'Overview' },
    ...(isPod || isWorkload ? [{ id: 'logs', label: 'Logs' }] : []),
    { id: 'yaml', label: 'YAML' },
    ...(kind?.key !== 'events' ? [{ id: 'events', label: 'Events' }] : []),
  ])

  function setTab(id: string) {
    app.navigate({ ...route, tab: id, container: id === 'logs' ? route.container : undefined }, { replace: true })
  }

  // A short status for the title line.
  let status = $derived.by((): { text: string; tone: string } | null => {
    if (!obj) return null
    if (row?.deleting) return { text: 'Terminating', tone: 'warn' }
    const s = obj.status ?? {}
    if (kind?.key === 'pods') {
      const cs = [...(s.initContainerStatuses ?? []), ...(s.containerStatuses ?? [])]
      const waiting = cs.find((c: any) => c.state?.waiting?.reason && c.state.waiting.reason !== 'PodInitializing')
      if (waiting) return { text: waiting.state.waiting.reason, tone: /BackOff|Err|Invalid/.test(waiting.state.waiting.reason) ? 'err' : 'warn' }
      const term = (s.containerStatuses ?? []).find((c: any) => c.state?.terminated && c.state.terminated.exitCode !== 0)
      if (term && s.phase !== 'Succeeded') return { text: term.state.terminated.reason || 'Error', tone: 'err' }
      const phase = s.phase ?? 'Unknown'
      const ready = (s.containerStatuses ?? []).every((c: any) => c.ready)
      if (phase === 'Running') return { text: ready ? 'Running' : 'Running, not ready', tone: ready ? 'ok' : 'warn' }
      return { text: phase, tone: phase === 'Succeeded' ? 'ok' : phase === 'Failed' ? 'err' : 'warn' }
    }
    if (typeof s.phase === 'string') return { text: s.phase, tone: /Active|Bound|Available|Running|Succeeded/.test(s.phase) ? 'ok' : /Failed|Lost/.test(s.phase) ? 'err' : 'warn' }
    const ready = (s.conditions ?? []).find((c: any) => c.type === 'Ready' || c.type === 'Available')
    if (ready) return { text: ready.status === 'True' ? ready.type : `Not ${ready.type.toLowerCase()}`, tone: ready.status === 'True' ? 'ok' : 'err' }
    return null
  })

  let copied = $state(false)
  function copyName() {
    copyText(route.name ?? '')
    copied = true
    setTimeout(() => (copied = false), 1200)
  }

  // Open the chat with a reference to this object. The AI reads the object
  // itself: its YAML can have values that must not leave this Mac.
  function ask() {
    if (!kind) return
    const lines = [`Kind: ${kind.kind} (${kind.key})`]
    if (route.ns) lines.push(`Namespace: ${route.ns}`)
    lines.push(`Name: ${route.name}`)
    if (status) lines.push(`Status: ${status.text}`)
    insights.ask(route.ctx, { label: `${kind.kind} ${route.name}`, text: lines.join('\n') })
  }
</script>

<div class="page">
  <header class="bar drag">
    <div class="crumbs no-drag">
      <button class="crumb" onclick={() => kind && app.openList(route.ctx, kind.key)}>{kind?.label ?? route.key}</button>
      {#if route.ns}
        <span class="slash">/</span>
        <span class="crumb-ns">{route.ns}</span>
      {/if}
    </div>
  </header>

  <div class="titleblock">
    <div class="tline">
      <h1 class="selectable" title={route.name}>{route.name}</h1>
      <button class="icon-btn" title="Copy name" onclick={copyName}><Icon name={copied ? 'check' : 'copy'} size={15} /></button>
      {#if status}<span class="badge {status.tone}">{status.text}</span>{/if}
      {#if row?.created}<span class="age" title={row.created}>{age(row.created, app.now)} old</span>{/if}
      <span class="kindtag mono">{kind?.kind}</span>
      {#if row && kind?.key === 'namespaces' && app.settings.insights.enabled && route.name}
        {@const on = insights.watched(route.ctx).includes(route.name)}
        <button
          class="btn ghost ask"
          aria-pressed={on}
          title={on ? 'Insights checks the logs of the apps in this namespace. Click to stop.' : 'Let Insights check the logs of the apps in this namespace'}
          onclick={() => insights.toggleWatch(route.ctx, route.name!)}><Icon name={on ? 'check' : 'bulb'} size={14} />{on ? 'App logs watched' : 'Watch app logs'}</button>
      {/if}
      {#if row && insights.aiOn(route.ctx)}
        <button class="btn ghost ask" title="Ask the AI about this object" onclick={ask}><Icon name="chat" size={14} />Ask</button>
      {/if}
    </div>
    <nav class="tabs" aria-label="Views">
      {#each tabs as t (t.id)}
        <button class="tab" class:active={tab === t.id} onclick={() => setTab(t.id)}>
          {t.label}
          {#if t.id === 'events' && evTable?.rows.length}
            <span class="tcount" class:warn={warnCount > 0}>{evTable.rows.length}</span>
          {/if}
        </button>
      {/each}
    </nav>
  </div>

  <div class="body">
    {#if !kind}
      <div class="empty"><strong>This cluster has no resource “{route.key}”.</strong></div>
    {:else if table?.status === 'error' && !row}
      <div class="empty"><Icon name="alert" size={20} /><strong>Bunting cannot read this object.</strong><span class="selectable">{table.error}</span></div>
    {:else if !table?.loaded}
      <div class="empty"><div class="spinner"></div></div>
    {:else if !row}
      <div class="empty">
        <strong>{kind.kind} {route.name} does not exist{route.ns ? ` in ${route.ns}` : ''}.</strong>
        <span>It was probably deleted.</span>
        <button class="btn" onclick={() => app.openList(route.ctx, kind!.key)}>Show all {kind.label.toLowerCase()}</button>
      </div>
    {:else if tab === 'yaml'}
      <YamlView
        yaml={row.yaml ?? ''}
        name="{route.name}.yaml"
        secret={kind.key === 'secrets'}
        {reveal}
        onreveal={(v) => (reveal = v)} />
    {:else if tab === 'logs' && isPod}
      <LogView ctx={route.ctx} pod={obj} initial={route.container} initialPrevious={route.previous} />
    {:else if tab === 'logs' && isWorkload}
      <LogView ctx={route.ctx} workload={obj} kindKey={kind.key} initial={route.container} />
    {:else if tab === 'events'}
      <EventsTable ctx={route.ctx} rows={evTable?.rows ?? []} showNamespace={false} showObject={false} loading={!evTable?.loaded} />
    {:else}
      <div class="ov">
        <Overview ctx={route.ctx} {kind} {obj} {row} {reveal} onreveal={(v) => (reveal = v)} events={evTable?.rows ?? []} />
      </div>
    {/if}
  </div>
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
    padding: 0 20px;
  }
  .crumbs {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: var(--fs-sm);
    color: var(--text-3);
  }
  .crumb {
    color: var(--accent);
  }
  .crumb:hover {
    text-decoration: underline;
  }
  .slash {
    color: var(--text-3);
  }
  .crumb-ns {
    color: var(--text-2);
  }
  .titleblock {
    padding: 0 20px 0;
    margin-top: -6px;
    border-bottom: 1px solid var(--line-soft);
  }
  .tline {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }
  h1 {
    margin: 0;
    font-size: var(--fs-xl);
    font-weight: 620;
    letter-spacing: -0.01em;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
    min-width: 0;
  }
  .age {
    color: var(--text-3);
    font-size: var(--fs-sm);
    white-space: nowrap;
  }
  .kindtag {
    margin-left: auto;
    color: var(--text-3);
    font-size: 11px;
  }
  .ask {
    flex: none;
    padding: 0 9px;
  }
  .tabs {
    display: flex;
    gap: 4px;
    margin-top: 8px;
  }
  .tab {
    position: relative;
    display: inline-flex;
    align-items: center;
    gap: 6px;
    height: 34px;
    padding: 0 10px;
    color: var(--text-2);
    font-weight: 500;
  }
  .tab:hover {
    color: var(--text);
  }
  .tab.active {
    color: var(--text);
  }
  .tab.active::after {
    content: '';
    position: absolute;
    left: 8px;
    right: 8px;
    bottom: -1px;
    height: 2px;
    border-radius: 2px;
    background: var(--text);
  }
  .tcount {
    padding: 0 6px;
    border-radius: 9px;
    background: var(--surface-2);
    color: var(--text-2);
    font-size: var(--fs-xs);
    line-height: 17px;
  }
  .tcount.warn {
    background: var(--warn-bg);
    color: var(--warn);
  }
  .body {
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
  }
  .ov {
    flex: 1;
    overflow: auto;
    padding: 20px 20px 40px;
  }
</style>
