<script lang="ts" module>
  import type { Scope } from '../lib/insightsreport'

  // What the user did on the page of each cluster: the tab, the open
  // findings, the scroll position. It stays while the app runs, so that Back
  // from an object goes to the same place.
  interface View {
    tab: Scope
    filter: string
    open: Record<string, boolean>
    sections: Record<string, boolean>
    // The number of findings that are rendered, see more.
    limit: number
    scroll: number
  }
  const PAGE = 60
  const views = $state<Record<string, View>>({})
  // The panel that offers the AI. null: it shows after the first checks.
  // "Not now" (false) is for all clusters: the user does not want to answer
  // the same question again on the next cluster.
  const offer = $state<{ open: boolean | null }>({ open: null })
</script>

<script lang="ts">
  import { onDestroy, onMount, tick } from 'svelte'
  import Icon from '../components/Icon.svelte'
  import AIOffer from '../components/insights/AIOffer.svelte'
  import ChatPanel from '../components/insights/ChatPanel.svelte'
  import FindingRow from '../components/insights/FindingRow.svelte'
  import SeverityMark from '../components/insights/SeverityMark.svelte'
  import StatStrip from '../components/insights/StatStrip.svelte'
  import Summary from '../components/insights/Summary.svelte'
  import WatchNamespaces from '../components/insights/WatchNamespaces.svelte'
  import { api, errText } from '../lib/api'
  import { plural } from '../lib/format'
  import { insights, PACKS } from '../lib/insights.svelte'
  import {
    agoText,
    askText,
    checkState,
    countFindings,
    filterFindings,
    markdownReport,
    modelName,
    packLabel,
    reportFileName,
    resolvedToday,
    scopePacks,
    SEVERITIES,
    SEVERITY_LABELS,
    skippedChecks,
    splitFindings,
    untilText,
  } from '../lib/insightsreport'
  import { app } from '../lib/state.svelte'
  import type { ClusterInfo, ClusterRoute, Finding } from '../lib/types'

  let { route, info }: { route: ClusterRoute; info: ClusterInfo } = $props()
  const ctx = route.ctx

  views[ctx] ??= { tab: 'all', filter: '', open: {}, sections: {}, limit: PAGE, scroll: 0 }
  const view = views[ctx]

  // The times on this page have steps of ten seconds. A text that changes
  // each second takes the attention from the findings.
  let now = $derived(Math.floor(app.now / 10_000) * 10_000)

  let report = $derived(insights.reports[ctx])
  let ai = $derived(insights.aiOn(ctx))
  let packs = $derived(report?.packs ?? [])
  let whole = $derived(checkState(packs, 'all'))
  let offered = $derived(!ai && (offer.open ?? whole.kind !== 'waiting'))
  let tab = $derived(view.tab)
  let counts = $derived(countFindings(report?.findings))
  let gone = $derived(resolvedToday(report?.findings, now))
  let shownPacks = $derived(scopePacks(packs, tab))
  let checks = $derived(checkState(packs, tab))
  // The Apps checks need the namespaces first.
  let setup = $derived(tab === 'apps' && shownPacks.some((p) => p.setup))
  let watching = $derived(tab === 'apps' && shownPacks.some((p) => p.enabled))
  let lists = $derived(splitFindings(report?.findings, tab))
  let active = $derived(filterFindings(lists.active, view.filter))
  let snoozed = $derived(filterFindings(lists.snoozed, view.filter))
  let resolved = $derived(filterFindings(lists.resolved, view.filter))
  let skipped = $derived(skippedChecks(packs, tab))
  let failed = $derived(shownPacks.filter((p) => p.enabled && p.error))
  let models = $derived([...new Set(shownPacks.filter((p) => p.enabled && p.model).map((p) => modelName(p.model)))].join(', '))
  let aiProblem = $derived.by(() => {
    const s = insights.ai
    if (!ai || !s || report?.aiPaused) return ''
    if (!s.available) return 'Bunting did not find Claude Code on this Mac. Install it, then look again in the settings.'
    if (app.settings.insights.auth === 'apiKey') return s.hasApiKey ? '' : 'There is no ANTHROPIC_API_KEY in your login shell.'
    return s.signedIn ? '' : 'Claude Code is not signed in. Run "claude auth login" in a terminal.'
  })

  // ---- layout ----
  // The chat is next to the findings when both have enough room. In the
  // window size that Bunting starts with, both have.
  const CHAT_BESIDE = 1040
  let width = $state(0)
  let chat = $derived(ai && insights.chatOpen)
  let scroller: HTMLDivElement | undefined = $state()
  let filterEl: HTMLInputElement | undefined = $state()

  onMount(() => {
    insights.init()
    insights.load(ctx)
    insights.loadAI()
    if (scroller) scroller.scrollTop = view.scroll
  })
  // Only now: the findings keep their "New" mark during the visit.
  onDestroy(() => {
    clearTimeout(noticeTimer)
    api.insightsSeen(ctx).catch(() => {})
  })

  // A long list renders in steps, when the user comes near its end.
  function more(el: HTMLElement) {
    const io = new IntersectionObserver((es) => es.some((e) => e.isIntersecting) && (view.limit += PAGE), { root: scroller, rootMargin: '600px' })
    io.observe(el)
    return { destroy: () => io.disconnect() }
  }

  // ---- messages ----
  interface Notice {
    text: string
    error?: boolean
    undo?: () => void
  }
  let notice = $state.raw<Notice | null>(null)
  let noticeTimer: ReturnType<typeof setTimeout> | undefined

  function say(n: Notice) {
    notice = n
    clearTimeout(noticeTimer)
    noticeTimer = setTimeout(() => (notice = null), n.error ? 12_000 : 7000)
  }

  // ---- actions ----
  let starting = $state(false)
  let running = $derived(starting || !!report?.running)

  async function run() {
    if (running) return
    starting = true
    try {
      await api.runInsights(ctx)
    } catch (e) {
      say({ text: `Bunting cannot run the checks: ${errText(e)}`, error: true })
    }
    starting = false
  }

  async function save() {
    if (!report) return
    const at = Date.now()
    const text = markdownReport(report, { name: app.displayName(ctx), production: app.isProduction(ctx), at })
    try {
      const path = await api.saveText(reportFileName(app.displayName(ctx), at), text)
      // Empty: the user closed the dialog.
      if (path) say({ text: `Report saved to ${path}` })
    } catch (e) {
      say({ text: `Bunting cannot save the report: ${errText(e)}`, error: true })
    }
  }

  function toggleChat() {
    insights.chatOpen = !insights.chatOpen
    if (insights.chatOpen) insights.chatFocus++
  }

  // Returns false when Bunting cannot save it. The form then stays open.
  async function snooze(f: Finding, days: number, reason: string): Promise<boolean> {
    const place = toggles().findIndex((el) => el.closest<HTMLElement>('[data-finding]')?.dataset.finding === f.id)
    try {
      await api.snoozeFinding(ctx, f.id, days, reason)
      say({ text: days ? `Snoozed for ${plural(days, 'day')}: ${f.title}` : `Risk accepted: ${f.title}`, undo: () => restore(f) })
    } catch (e) {
      say({ text: `Bunting cannot save this: ${errText(e)}`, error: true })
      return false
    }
    // The row with the focus is gone. Go on with the row that took its place.
    await tick()
    if (document.activeElement === document.body) {
      const all = toggles()
      all[Math.min(place, all.length - 1)]?.focus({ preventScroll: true })
    }
    return true
  }

  function toggles(): HTMLElement[] {
    return [...(scroller?.querySelectorAll<HTMLElement>('[data-finding] .toggle') ?? [])]
  }

  async function restore(f: Finding) {
    try {
      await api.unsnoozeFinding(ctx, f.id)
      notice = null
    } catch (e) {
      say({ text: `Bunting cannot save this: ${errText(e)}`, error: true })
    }
  }

  // ---- tabs and links ----
  function setTab(t: Scope) {
    view.tab = t
    view.limit = PAGE
  }

  let flash = $state('')
  // Go from the summary to a finding: show it, open it, and scroll to it.
  async function goTo(f: Finding) {
    if (view.tab !== 'all' && view.tab !== f.pack) view.tab = f.pack
    view.filter = ''
    if (f.resolvedAt) view.sections.resolved = true
    else if (f.snooze) view.sections.snoozed = true
    await tick()
    view.limit = Math.max(view.limit, lists.active.findIndex((x) => x.id === f.id) + 20)
    view.open[f.id] = true
    flash = ''
    await tick()
    flash = f.id
    await tick()
    const el = scroller?.querySelector<HTMLElement>(`[data-finding="${CSS.escape(f.id)}"]`)
    el?.scrollIntoView({ block: 'start', behavior: 'smooth' })
    el?.querySelector<HTMLElement>('button')?.focus({ preventScroll: true })
  }

  function onKey(e: KeyboardEvent) {
    if (app.paletteOpen || app.settingsOpen || app.switcherOpen || app.customizing) return
    const t = e.target as HTMLElement | null
    const typing = !!t && (/^(INPUT|TEXTAREA|SELECT)$/.test(t.tagName) || t.isContentEditable)
    if (e.key === '/' && !typing && !e.metaKey && !e.ctrlKey) {
      e.preventDefault()
      filterEl?.focus()
      filterEl?.select()
    } else if (e.key === 'Escape' && t === filterEl) {
      // The chat stops its answer with the same key.
      e.preventDefault()
      if (view.filter) view.filter = ''
      else filterEl?.blur()
    }
  }

  // The arrow keys go from one finding to the next.
  function onListKey(e: KeyboardEvent) {
    const from = e.target as HTMLElement
    if ((e.key !== 'ArrowDown' && e.key !== 'ArrowUp') || !from.classList.contains('toggle')) return
    e.preventDefault()
    const all = [...(e.currentTarget as HTMLElement).querySelectorAll<HTMLElement>('.toggle')]
    all[all.indexOf(from) + (e.key === 'ArrowDown' ? 1 : -1)]?.focus()
  }
</script>

<svelte:window onkeydown={onKey} />

{#snippet warn(title: string, text: string)}
  <p class="warn-box selectable"><Icon name="alert" size={15} /><span><strong>{title}</strong> {text}</span></p>
{/snippet}

{#snippet rows(list: Finding[])}
  {#each list as f (f.id)}
    <FindingRow
      {f}
      {ctx}
      {now}
      open={!!view.open[f.id]}
      showPack={tab === 'all'}
      flash={flash === f.id}
      ontoggle={() => (view.open[f.id] = !view.open[f.id])}
      onask={ai && !f.resolvedAt ? () => insights.ask(ctx, { label: f.title, text: askText(f) }) : undefined}
      onsnooze={!f.resolvedAt && !f.snooze ? (days, reason) => snooze(f, days, reason) : undefined}
      onrestore={!f.resolvedAt && f.snooze ? () => restore(f) : undefined} />
  {/each}
{/snippet}

{#snippet section(id: string, title: string, count: number, body: import('svelte').Snippet)}
  {#if count}
    <section>
      <button class="sec-h" aria-expanded={!!view.sections[id]} onclick={() => (view.sections[id] = !view.sections[id])}>
        <span class="chev" class:open={view.sections[id]}><Icon name="chevron-right" size={13} /></span>{title}<span class="n num">{count}</span>
      </button>
      {#if view.sections[id]}<div class="panel list">{@render body()}</div>{/if}
    </section>
  {/if}
{/snippet}

{#snippet snoozedRows()}{@render rows(snoozed)}{/snippet}
{#snippet resolvedRows()}{@render rows(resolved)}{/snippet}
{#snippet skippedRows()}
  {#each skipped as c (c.pack + c.check)}
    <div class="skip">
      <span class="s-title">{c.title}</span>
      <span class="s-reason selectable">{c.reason}</span>
      {#if tab === 'all'}<span class="s-pack">{packLabel(c.pack)}</span>{/if}
    </div>
  {/each}
{/snippet}

<div class="page" bind:clientWidth={width}>
  <header class="bar drag">
    <div class="title">
      <h1>Insights</h1>
      <span class="sub">Kubernetes {info.version}{report?.stats ? `, ${plural(report.stats.namespaces, 'namespace')}` : ''}</span>
    </div>
    <div class="tools no-drag">
      <button class="btn" aria-disabled={running} title="Run all checks now" onclick={run}>
        <span class="run" class:spin={running}><Icon name="refresh" size={14} /></span>{running ? 'Running' : 'Run now'}
      </button>
      {#if ai}
        <button class="btn" class:on={chat} aria-pressed={chat} title="Ask questions about this cluster" onclick={toggleChat}><Icon name="chat" size={14} />Chat</button>
      {/if}
      <button class="icon-btn" title="Export the report as Markdown" aria-label="Export" disabled={!report} onclick={save}><Icon name="download" /></button>
      <button class="icon-btn" title="Settings of the insights for this cluster" aria-label="Settings" onclick={() => insights.openSettings(ctx)}><Icon name="gear" /></button>
    </div>
  </header>

  <div class="cols">
    <div class="scroll" bind:this={scroller} onscroll={() => (view.scroll = scroller!.scrollTop)}>
      {#if !report}
        {#if insights.errors[ctx]}
          <div class="empty">
            <Icon name="alert" size={20} />
            <strong>Bunting cannot read the insights.</strong>
            <span class="selectable">{insights.errors[ctx]}</span>
            <button class="btn" onclick={() => insights.load(ctx)}>Try again</button>
          </div>
        {:else}
          <div class="empty"><div class="spinner"></div></div>
        {/if}
      {:else}
        <section class="verdict">
          <h2>
            {#if counts.all.total}
              {#each SEVERITIES as s (s)}
                {#if counts.all.by[s]}
                  <span class="sev"><SeverityMark severity={s} size={18} label={false} />{counts.all.by[s]} {s === 'critical' ? 'critical' : s === 'warning' ? (counts.all.by[s] === 1 ? 'warning' : 'warnings') : counts.all.by[s] === 1 ? 'note' : 'notes'}</span>
                {/if}
              {/each}
            {:else if whole.kind === 'waiting'}
              {running ? 'The first checks run now' : 'The checks did not run yet'}
            {:else if whole.kind === 'partial'}
              No findings, but some checks did not run
            {:else if whole.kind === 'off'}
              All checks are off
            {:else}
              <span class="sev clean"><Icon name="check" size={19} stroke={2} />No findings</span>
            {/if}
            {#if counts.all.fresh || gone}
              <span class="changes">
                {#if counts.all.fresh}<span class="fresh">{counts.all.fresh} new since your last visit</span>{/if}
                {#if gone}<span>{gone} resolved in the last day</span>{/if}
              </span>
            {/if}
          </h2>
          <p class="status">
            <!-- With no result yet, the title above says it. -->
            {#if whole.kind !== 'waiting' && whole.kind !== 'off'}
              <span class="num">
                {#if running}Checking now{:else if checks.lastRun}Checked {agoText(checks.lastRun, now)}{:else if setup}No namespace is selected for the Apps checks{:else if checks.kind === 'off'}The {packLabel(tab)} checks are off{:else}The {packLabel(tab)} checks did not run yet{/if}{#if !running && !report.paused && checks.nextRun}, next check {untilText(checks.nextRun, now)}{/if}
              </span>
            {/if}
            {#if ai}
              <span class="num">
                {models || 'AI is on'}{#if report.usage.known}, used {Math.round(report.usage.fiveHour * 100)}% of the 5-hour limit, {Math.round(report.usage.week * 100)}% of the week{/if}
              </span>
            {:else}
              <span>AI is off for this cluster{#if !offered}<button class="linkish" onclick={() => (offer.open = true)}>Set up</button>{/if}</span>
            {/if}
          </p>
        </section>

        {#if report.paused}{@render warn('The checks are paused.', report.paused)}{/if}
        {#each failed as p (p.pack)}{@render warn(`The ${packLabel(p.pack)} checks failed.`, p.error ?? '')}{/each}
        {#if ai && report.aiPaused}{@render warn('The AI is paused.', report.aiPaused)}{/if}
        {#if aiProblem}{@render warn('The AI cannot run.', aiProblem)}{/if}

        {#if report.stats}<StatStrip {ctx} stats={report.stats} />{/if}

        {#if offered}<AIOffer {ctx} onlater={() => (offer.open = false)} />{/if}

        <div class="tabrow">
          <div class="tabs" role="group" aria-label="Checks">
            {#each [{ id: 'all' as const, label: 'All', about: 'The findings of all checks.' }, ...PACKS] as t (t.id)}
              {@const c = counts[t.id]}
              {@const off = checkState(packs, t.id).kind === 'off'}
              {@const toSet = packs.some((p) => p.pack === t.id && p.setup)}
              <button class="tab" class:active={tab === t.id} class:off aria-pressed={tab === t.id} title={toSet ? 'Select the namespaces whose app logs Bunting checks.' : off ? `The ${t.label} checks are off.` : t.about} onclick={() => setTab(t.id)}>
                {t.label}
                {#if c.total}<span class="tcount num {c.worst}" title={c.worst ? `The highest severity is ${SEVERITY_LABELS[c.worst].toLowerCase()}` : ''}>{c.total}</span>
                {:else if off}<span class="off-word">{toSet ? 'Set up' : 'Off'}</span>{/if}
              </button>
            {/each}
          </div>
          <label class="field filter" title="Text matches the title, the namespace and the object names.">
            <Icon name="filter" size={13} />
            <input bind:this={filterEl} bind:value={view.filter} placeholder="Filter findings" spellcheck="false" autocomplete="off" />
            {#if view.filter}
              <span class="hits num">{active.length} of {lists.active.length}</span>
              <button class="x" onclick={() => (view.filter = '')} title="Clear"><Icon name="x" size={12} /></button>
            {:else}
              <span class="kbd">/</span>
            {/if}
          </label>
        </div>

        {#if watching}
          <div class="watchrow">
            <span class="w-label">Reads the logs of</span>
            <WatchNamespaces {ctx} />
            {#if ai && !insights.cluster(ctx).logs}
              <span class="w-note">The AI does not get these findings, because it has no permission for logs.<button class="linkish" title="Send parts of the app logs to Anthropic with the findings, and let the chat read logs" onclick={() => insights.setCluster(ctx, { logs: true })}>Let the AI read logs</button></span>
            {/if}
          </div>
        {/if}

        <!-- The filter is about the findings, so they come first then. -->
        {#if ai && !view.filter}
          <Summary packs={shownPacks} scope={tab} findings={report.findings ?? []} {now} onpack={setTab} onfinding={goTo} />
        {/if}

        {#if setup}
          <section class="setup">
            <h3>Watch the apps that matter most</h3>
            <p>
              Select one or more namespaces. Bunting then reads the last minutes of their app logs in the loop, and shows crashes in the code, errors that come again and
              again, connections that fail, and requests that end with a server error.
            </p>
            <p>The checks run on this Mac. {ai && insights.cluster(ctx).logs ? 'The AI also gets the findings, because you permit it to read logs.' : 'The AI does not get the logs, unless you permit it.'}</p>
            <WatchNamespaces {ctx} primary />
          </section>
        {:else}
        <!-- svelte-ignore a11y_no_static_element_interactions -->
        <div class="panel list" onkeydown={onListKey}>
          {#if active.length}
            {@render rows(active.slice(0, view.limit))}
            {#if active.length > view.limit}{#key view.limit}<div class="more" use:more><span class="spinner"></span></div>{/key}{/if}
          {:else if lists.active.length}
            <div class="none"><span>No findings match “{view.filter}”.</span><button class="linkish" onclick={() => (view.filter = '')}>Clear the filter</button></div>
          {:else if checks.kind === 'ok'}
            <div class="none ok"><Icon name="check" size={15} /><span>No findings. {plural(checks.checks, 'check')} ran {agoText(checks.lastRun, now)}.</span></div>
          {:else if checks.kind === 'partial'}
            <div class="none"><Icon name="info" size={15} /><span>No findings, but the result is not complete. {checks.checks ? `${plural(checks.checks, 'check')} ran ${agoText(checks.lastRun, now)}. ` : ''}{checks.gap}</span></div>
          {:else if checks.kind === 'off'}
            <div class="none"><span>{tab === 'all' ? 'All checks' : `The ${packLabel(tab)} checks`} are off for this cluster.</span><button class="linkish" onclick={() => insights.openSettings(ctx)}>Open settings</button></div>
          {:else}
            <div class="none">{#if running}<span class="spinner"></span><span>The checks run now.</span>{:else}<Icon name="clock" size={15} /><span>These checks did not run yet, so there is no result.</span><button class="linkish" onclick={run}>Run now</button>{/if}</div>
          {/if}
        </div>
        {/if}

        <div class="secs">
          {@render section('snoozed', 'Snoozed and accepted', snoozed.length, snoozedRows)}
          {@render section('resolved', 'Resolved', resolved.length, resolvedRows)}
          {@render section('skipped', 'Checks that did not run', skipped.length, skippedRows)}
        </div>
      {/if}
    </div>

    {#if chat}
      <aside class="chat" class:over={width < CHAT_BESIDE} aria-label="Chat"><ChatPanel {ctx} /></aside>
    {/if}

    <div class="toast-area" class:beside={chat && width >= CHAT_BESIDE} class:above={chat && width < CHAT_BESIDE} role="status">
      {#if notice}
        <div class="toast" class:err={notice.error}>
          <span class="selectable" title={notice.text}>{notice.text}</span>
          {#if notice.undo}<button class="linkish" onclick={notice.undo}>Undo</button>{/if}
          <button class="x" title="Close" onclick={() => (notice = null)}><Icon name="x" size={13} /></button>
        </div>
      {/if}
    </div>
  </div>
</div>

<style>
  .setup {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 7px;
    padding: 14px 16px 16px;
    border-radius: var(--r-lg);
    border: 1px solid var(--line);
  }
  .setup h3 {
    margin: 0;
    font-size: var(--fs-md);
    font-weight: 600;
  }
  .setup p {
    max-width: 90ch;
    margin: 0;
    color: var(--text-2);
  }
  .setup :global(.watch) {
    margin-top: 5px;
  }
  .watchrow {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px 10px;
  }
  .w-label,
  .w-note {
    color: var(--text-3);
    font-size: var(--fs-sm);
  }
  .w-note .linkish {
    margin-left: 8px;
  }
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
    gap: 12px;
    padding: 0 14px 0 20px;
  }
  .title {
    display: flex;
    align-items: baseline;
    gap: 10px;
    min-width: 0;
  }
  h1 {
    margin: 0;
    font-size: var(--fs-lg);
    font-weight: 620;
  }
  .sub {
    min-width: 0;
    color: var(--text-3);
    font-size: var(--fs-sm);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .tools {
    flex: none;
    display: flex;
    align-items: center;
    gap: 6px;
  }
  .run {
    display: inline-flex;
  }
  .run.spin {
    animation: spin 0.9s linear infinite;
  }

  .cols {
    position: relative;
    flex: 1;
    min-height: 0;
    display: flex;
  }
  .scroll {
    flex: 1;
    min-width: 0;
    overflow: auto;
    display: flex;
    flex-direction: column;
    gap: 12px;
    padding: 6px 20px 40px;
  }
  /* The children keep their height: the box scrolls, it does not shrink
     them. */
  .scroll > :global(*) {
    flex: none;
  }
  .chat {
    flex: none;
    width: 400px;
    min-width: 0;
    border-left: 1px solid var(--line-soft);
    border-top: 1px solid var(--line-soft);
    background: var(--bg);
    overflow: hidden;
  }
  .chat.over {
    position: absolute;
    top: 0;
    right: 0;
    bottom: 0;
    z-index: 4;
    width: min(400px, calc(100% - 48px));
    border-left-color: var(--line);
    box-shadow: var(--shadow-pop);
  }

  h2 {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 2px 18px;
    margin: 0;
    font-size: var(--fs-xl);
    font-weight: 620;
    letter-spacing: -0.01em;
  }
  .sev {
    display: inline-flex;
    align-items: center;
    gap: 7px;
  }
  .clean :global(.icon) {
    color: var(--ok);
  }
  .changes {
    display: inline-flex;
    flex-wrap: wrap;
    gap: 0 14px;
    color: var(--text-2);
    font-size: var(--fs-sm);
    font-weight: 500;
    letter-spacing: 0;
  }
  .fresh {
    color: var(--accent);
  }
  .status {
    display: flex;
    flex-wrap: wrap;
    gap: 0 20px;
    margin: 3px 0 0;
    color: var(--text-3);
    font-size: var(--fs-sm);
  }
  .status .linkish {
    margin-left: 8px;
  }
  .warn-box {
    display: flex;
    gap: 8px;
    margin: 0;
    padding: 8px 12px;
    border-radius: var(--r-md);
    background: var(--warn-bg);
    color: var(--warn);
    overflow-wrap: anywhere;
  }
  .warn-box strong {
    font-weight: 600;
  }
  .warn-box :global(.icon) {
    margin-top: 2px;
  }

  .tabrow {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 6px 16px;
    border-bottom: 1px solid var(--line-soft);
  }
  .tabs {
    display: flex;
    flex-wrap: wrap;
    gap: 2px;
    margin-left: -9px;
  }
  .tab {
    position: relative;
    display: inline-flex;
    align-items: center;
    gap: 6px;
    height: 36px;
    padding: 0 9px;
    color: var(--text-2);
    font-weight: 500;
    white-space: nowrap;
  }
  .tab:hover,
  .tab.active {
    color: var(--text);
  }
  .tab.off:not(.active) {
    color: var(--text-3);
    font-weight: 400;
  }
  .tab.active::after {
    content: '';
    position: absolute;
    left: 9px;
    right: 9px;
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
    font-weight: 600;
    line-height: 17px;
  }
  .tcount.critical {
    background: var(--err-bg);
    color: var(--err);
  }
  .tcount.warning {
    background: var(--warn-bg);
    color: var(--warn);
  }
  .off-word {
    font-size: var(--fs-xs);
  }
  .filter {
    flex: 1 1 130px;
    max-width: 240px;
    min-width: 130px;
    margin-bottom: 4px;
  }
  .hits {
    font-size: var(--fs-xs);
    white-space: nowrap;
  }
  .x {
    display: grid;
    place-items: center;
    flex: none;
    color: var(--text-3);
  }
  .x:hover {
    color: var(--text);
  }

  .panel {
    border-radius: var(--r-lg);
    background: var(--surface);
    border: 1px solid var(--line-soft);
    overflow: hidden;
  }
  .list {
    container: list / inline-size;
  }
  .more {
    display: grid;
    place-items: center;
    height: 46px;
  }
  .none {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 4px 8px;
    padding: 14px 16px;
    color: var(--text-2);
  }
  .none > span:not(.spinner) {
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .none :global(.icon) {
    color: var(--text-3);
  }
  .none.ok :global(.icon) {
    color: var(--ok);
  }

  .secs {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .sec-h {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    height: 28px;
    padding: 0 8px 0 0;
    border-radius: var(--r-sm);
    color: var(--text-2);
    font-weight: 500;
  }
  .sec-h:hover {
    color: var(--text);
  }
  .sec-h .n {
    color: var(--text-3);
    font-size: var(--fs-sm);
    font-weight: 400;
  }
  .chev {
    display: inline-flex;
    color: var(--text-3);
    transition: transform 140ms var(--ease);
  }
  .chev.open {
    transform: rotate(90deg);
  }
  .secs .list {
    margin: 4px 0 12px;
  }
  .skip {
    display: flex;
    align-items: baseline;
    gap: 14px;
    padding: 9px 14px;
    border-bottom: 1px solid var(--line-soft);
  }
  .skip:last-child {
    border-bottom: 0;
  }
  .s-title {
    flex: 0 1 260px;
    min-width: 0;
    font-weight: 500;
    overflow-wrap: anywhere;
  }
  .s-reason {
    flex: 1;
    min-width: 0;
    color: var(--text-2);
    font-size: var(--fs-sm);
    overflow-wrap: anywhere;
  }
  .s-pack {
    color: var(--text-3);
    font-size: var(--fs-sm);
  }

  .toast-area {
    position: absolute;
    left: 20px;
    right: 20px;
    bottom: 16px;
    z-index: 6;
    display: flex;
    justify-content: center;
    pointer-events: none;
  }
  /* Not on the text field of the chat. */
  .toast-area.beside {
    right: 420px;
  }
  .toast-area.above {
    bottom: 130px;
  }
  .toast {
    display: flex;
    align-items: center;
    gap: 12px;
    min-width: 0;
    max-width: 620px;
    padding: 8px 12px 8px 14px;
    border-radius: var(--r-md);
    background: var(--surface-2);
    box-shadow: var(--shadow-pop);
    pointer-events: auto;
  }
  .toast span {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .toast.err span {
    color: var(--err);
    white-space: normal;
    overflow-wrap: anywhere;
  }
</style>
