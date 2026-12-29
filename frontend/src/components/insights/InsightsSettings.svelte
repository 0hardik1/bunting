<script lang="ts">
  import { onDestroy, onMount, untrack } from 'svelte'
  import Flag from '../Flag.svelte'
  import Icon from '../Icon.svelte'
  import SettingsModel from './SettingsModel.svelte'
  import SettingsPack from './SettingsPack.svelte'
  import SettingsSelect from './SettingsSelect.svelte'
  import SettingsText from './SettingsText.svelte'
  import { api } from '../../lib/api'
  import { insights, PACKS } from '../../lib/insights.svelte'
  import { app } from '../../lib/state.svelte'
  import type { InsightsSettings } from '../../lib/types'

  let set = $derived(app.settings.insights)

  function save<K extends keyof InsightsSettings>(k: K, v: InsightsSettings[K]) {
    app.settings.insights[k] = v
    app.saveSettings()
  }

  // ---- Claude Code ----
  let ai = $derived(insights.ai)
  let checking = $state(false)
  let byKey = $derived(set.auth === 'apiKey')

  onMount(() => {
    if (!insights.ai) insights.loadAI()
  })

  async function checkAgain() {
    checking = true
    await insights.loadAI(true)
    checking = false
  }

  let ready = $derived(byKey ? !!ai?.hasApiKey : !!ai?.signedIn)
  let account = $derived.by(() => {
    if (!ai) return ''
    if (byKey) return ai.hasApiKey ? 'with your API key' : 'no API key'
    if (!ai.signedIn) return 'not signed in'
    return ai.plan ? `signed in (${ai.plan[0].toUpperCase()}${ai.plan.slice(1)} plan)` : 'signed in'
  })

  // ---- the clusters ----

  // The cluster that the user came from, then the ones with the AI, then
  // the recent ones. The order stays the same while the section is open, so
  // that no row moves away from the pointer.
  const start = untrack(() => (app.contexts.some((c) => c.name === insights.settingsCtx) ? insights.settingsCtx : ''))
  const FIRST = 6
  const order = untrack(() => {
    const recent = app.settings.recent
    const rank = (n: string) => (n === start ? 0 : insights.cluster(n).ai ? 1 : recent.includes(n) ? 2 : 3)
    return app.contexts.map((c) => c.name).sort((a, b) => rank(a) - rank(b) || a.localeCompare(b))
  })
  let all = $state(order.length <= FIRST + 2)
  // The production cluster that waits for the second click.
  let asking = $state('')

  function setAI(ctx: string, on: boolean, box?: HTMLInputElement) {
    if (on && app.isProduction(ctx) && asking !== ctx) {
      asking = ctx
      if (box) box.checked = false
      return
    }
    asking = ''
    insights.setCluster(ctx, { ai: on })
  }

  // The first button of the question gets the focus, so that the keyboard
  // can answer it.
  function focus(el: HTMLElement) {
    el.focus()
  }

  // ---- the checks ----
  let scope = $state(start)
  let scopes = $derived([
    { value: '', label: 'All clusters' },
    ...order.map((n) => ({ value: n, label: insights.cluster(n).packs ? `${app.displayName(n)} (changed)` : app.displayName(n) })),
  ])

  let clustersEl: HTMLElement | undefined = $state()
  onMount(() => {
    if (start) clustersEl?.scrollIntoView({ block: 'start' })
  })
  // The next time, the section starts with the defaults again.
  onDestroy(() => (insights.settingsCtx = ''))

  // ---- notifications ----
  let refused = $state(false)

  async function setNotify(box: HTMLInputElement) {
    refused = false
    if (!box.checked) return save('notify', false)
    const ok = await api.requestNotifications().catch(() => false)
    refused = !ok
    box.checked = ok
    if (ok) save('notify', true)
  }

  // ---- namespaces ----
  function checkNamespace(v: string): string {
    return !v || /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/.test(v) ? '' : 'The name of a namespace has only small letters, numbers and hyphens.'
  }

  function addNamespace(v: string) {
    if (v && !set.ignoredNamespaces.includes(v)) save('ignoredNamespaces', [...set.ignoredNamespaces, v])
  }
</script>

<div class="opt first">
  <div>
    <strong>Use Insights</strong>
    <p>Bunting checks your connected clusters in a loop and shows what needs attention. The checks only read, and they work without AI.</p>
  </div>
  <input type="checkbox" aria-label="Use Insights" checked={set.enabled} onchange={(e) => save('enabled', e.currentTarget.checked)} />
</div>

{#if set.enabled}
  <section>
    <h3>AI</h3>
    <p class="intro">Claude can explain the findings and answer questions. Bunting uses the Claude Code that is installed on this Mac.</p>

    <div class="status">
      {#if !ai}
        <span class="spinner"></span>
        <div class="s-main"><strong>Looking for Claude Code</strong></div>
      {:else if !ai.available}
        <span class="dot warn"></span>
        <div class="s-main">
          <strong>Bunting did not find Claude Code on this Mac</strong>
          <p>Install it from <span class="mono selectable">claude.com/claude-code</span>, then check again.</p>
          {#if ai.error}<p class="selectable">{ai.error}</p>{/if}
        </div>
      {:else}
        <span class="dot {ready ? 'ok' : 'warn'}"></span>
        <div class="s-main">
          <strong>Claude Code {ai.version.replace(/\s*\(.*\)$/, '')}, {account}</strong>
          {#if !byKey && !ai.signedIn}<p>To sign in, run <span class="mono selectable">claude auth login</span> in a terminal. Then check again.</p>{/if}
          {#if ai.error}<p class="selectable">{ai.error}</p>{/if}
          <p class="path mono selectable" title={ai.path}>{ai.path}</p>
        </div>
      {/if}
      <button class="btn" onclick={checkAgain} disabled={checking || !ai}>{#if checking}<span class="spinner"></span>{/if}Check again</button>
    </div>

    <div class="opt">
      <div>
        <strong>Account</strong>
        <p>
          {#if byKey}Uses the variable <span class="mono">ANTHROPIC_API_KEY</span> of your login shell. Anthropic bills the use to this key.
          {:else}Uses the sign-in of Claude Code. The use counts against the limits of your plan.{/if}
        </p>
        {#if ai && !ai.hasApiKey}
          <p class:tone-warn={byKey}>{byKey ? 'Bunting cannot find this variable, so the AI does not work now.' : 'To use an API key, set ANTHROPIC_API_KEY in your login shell. Then check again.'}</p>
        {/if}
      </div>
      <div class="seg" role="group" aria-label="Account">
        <button class:on={!byKey} aria-pressed={!byKey} onclick={() => save('auth', 'login')}>Claude Code sign-in</button>
        <button
          class:on={byKey}
          aria-pressed={byKey}
          disabled={!byKey && !ai?.hasApiKey}
          title={!byKey && !ai?.hasApiKey ? 'ANTHROPIC_API_KEY is not in your login shell' : undefined}
          onclick={() => save('auth', 'apiKey')}>API key</button>
      </div>
    </div>
    <div class="opt">
      <div><strong>Model for the loop</strong><p>Explains the findings after the checks. A small model uses less of your limits.</p></div>
      <div class="end"><SettingsModel label="Model for the loop" value={set.model} onchange={(v) => save('model', v)} /></div>
    </div>
    <div class="opt">
      <div><strong>Model for the chat</strong><p>Answers your questions. You can also select it in the chat.</p></div>
      <div class="end"><SettingsModel label="Model for the chat" value={set.chatModel} onchange={(v) => save('chatModel', v)} /></div>
    </div>
    <div class="opt">
      <div>
        <strong>Pause the loop near a plan limit</strong>
        <p>{byKey ? 'An API key has no plan limits, so this has no effect now.' : set.pauseAt ? `The loop does not call the AI when you used ${set.pauseAt}% of a limit. The checks continue. 0 means never pause.` : 'The loop never pauses. Write a number from 1 to 100 to keep a part of your limits for other work.'}</p>
      </div>
      <div class="pct">
        <SettingsText
          label="Pause the loop at this percent of a plan limit"
          width="52px"
          value={String(set.pauseAt)}
          check={(v) => (/^\d{1,3}$/.test(v) && +v <= 100 ? '' : '0 to 100')}
          oncommit={(v) => save('pauseAt', +v)} />
        <span>%</span>
      </div>
    </div>
  </section>

  <section bind:this={clustersEl}>
    <h3>Clusters that use the AI</h3>
    <div class="intro">
      <p>The AI is off until you turn it on for a cluster.</p>
      <ul>
        <li><strong>AI</strong> sends names, status, events and configuration to Anthropic. Bunting hides the values of Secrets, ConfigMaps and environment variables first.</li>
        <li><strong>Logs</strong> lets the AI read the logs of pods, in the chat and in the findings of Apps. Bunting hides what looks like a password, but logs can also have personal data.</li>
      </ul>
    </div>
    <div class="clusters">
      <div class="c-row c-head" aria-hidden="true"><span class="cn"></span><span class="cb">AI</span><span class="cb">Logs</span></div>
      {#each all ? order : order.slice(0, FIRST) as n (n)}
        {@const c = insights.cluster(n)}
        {@const name = app.displayName(n)}
        <div class="c-row">
          <Flag spec={app.flag(n)} size={20} production={app.isProduction(n)} />
          <span class="cn" title={n}>{name}</span>
          {#if app.isProduction(n)}<span class="prod">Production</span>{/if}
          <label class="cb"><input type="checkbox" aria-label="AI for {name}" checked={c.ai} onchange={(e) => setAI(n, e.currentTarget.checked, e.currentTarget)} /></label>
          <label class="cb"
            ><input
              type="checkbox"
              aria-label="Logs for {name}"
              title={c.ai ? undefined : 'Turn on the AI first'}
              disabled={!c.ai}
              checked={c.ai && c.logs}
              onchange={(e) => insights.setCluster(n, { logs: e.currentTarget.checked })} /></label>
        </div>
        {#if asking === n}
          <div class="ask" role="alert">
            <Icon name="alert" size={15} />
            <span>{name} is a production cluster. Make sure that your company permits this.</span>
            <button class="btn" use:focus onclick={() => setAI(n, true)}>Turn on the AI</button>
            <button class="btn ghost" onclick={() => (asking = '')}>Cancel</button>
          </div>
        {/if}
      {:else}
        <p class="muted">No context found.</p>
      {/each}
    </div>
    {#if !all}<button class="linkish more" onclick={() => (all = true)}>Show all {order.length} clusters</button>{/if}
  </section>

  <section>
    <div class="h-row">
      <h3>Checks</h3>
      <SettingsSelect label="Clusters that these settings are for" options={scopes} value={scope} onchange={(v) => (scope = v)} />
    </div>
    <p class="intro">
      {scope ? `These settings are for ${app.displayName(scope)} only. What you do not change follows the settings of all clusters.` : 'These settings are for all clusters. Select a cluster to change them for this cluster only.'}
      The interval is for the checks. Bunting calls the AI only when the findings changed.
    </p>
    {#key scope}
      {#each PACKS as p (p.id)}<SettingsPack pack={p} {scope} />{/each}
    {/key}
  </section>

  <section>
    <h3>Notifications and exceptions</h3>
    <div class="opt">
      <div>
        <strong>Tell me about new critical findings</strong>
        <p>Shows a macOS notification for each one.</p>
        {#if refused}
          <p class="tone-warn" role="alert">macOS does not permit it. Open System Settings, Notifications, Bunting, and turn on Allow notifications. Then try again.</p>
        {/if}
      </div>
      <input type="checkbox" aria-label="Tell me about new critical findings" checked={set.notify} onchange={(e) => setNotify(e.currentTarget)} />
    </div>
    <div class="ns">
      <strong>Namespaces to ignore</strong>
      <p>The checks of the configuration skip these namespaces, for example the checks for limits and privileged pods. Bunting still tells you about crashes in them.</p>
      <div class="chips">
        {#each set.ignoredNamespaces as n (n)}
          <span class="chip"
            >{n}<button
              aria-label="Remove {n}"
              title="Remove"
              onclick={() => save('ignoredNamespaces', set.ignoredNamespaces.filter((x) => x !== n))}><Icon name="x" size={11} stroke={2} /></button
            ></span>
        {/each}
        <SettingsText label="Add a namespace" placeholder="Add a namespace" width="170px" value="" clear check={checkNamespace} oncommit={addNamespace} />
      </div>
    </div>
  </section>
{/if}

<style>
  section {
    margin-top: 26px;
    scroll-margin-top: 16px;
  }
  h3 {
    margin: 0;
    font-size: var(--fs-lg);
    font-weight: 620;
  }
  strong {
    font-weight: 560;
  }
  p {
    margin: 2px 0 0;
    color: var(--text-3);
    font-size: var(--fs-sm);
  }
  p.tone-warn {
    color: var(--warn);
  }
  .intro {
    max-width: 78ch;
    margin: 3px 0 0;
    color: var(--text-2);
    font-size: var(--fs-sm);
  }
  .intro p {
    color: inherit;
  }
  .intro ul {
    margin: 4px 0 0;
    padding-left: 17px;
  }
  .intro li {
    margin-top: 2px;
  }
  .intro li::marker {
    color: var(--text-3);
  }
  .opt {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 24px;
    padding: 12px 0;
    border-bottom: 1px solid var(--line-soft);
  }
  .opt.first {
    padding-top: 4px;
  }
  .opt > :first-child {
    min-width: 0;
  }
  input[type='checkbox'] {
    flex: none;
    margin: 0;
  }
  .status {
    display: flex;
    align-items: flex-start;
    gap: 10px;
    margin-top: 10px;
    padding: 10px 10px 10px 13px;
    border-radius: var(--r-md);
    background: var(--bg);
    border: 1px solid var(--line-soft);
  }
  .status > .dot {
    margin-top: 6px;
  }
  .status > .spinner {
    margin-top: 2px;
  }
  .s-main {
    flex: 1;
    min-width: 0;
    align-self: center;
  }
  .status .path {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: var(--fs-xs);
  }
  .btn:disabled {
    opacity: 0.5;
  }
  .seg {
    display: inline-flex;
    flex: none;
    padding: 2px;
    border-radius: var(--r-md);
    background: var(--bg);
    border: 1px solid var(--line);
  }
  .seg button {
    height: 26px;
    padding: 0 11px;
    border-radius: 5px;
    color: var(--text-2);
    font-weight: 500;
  }
  .seg button.on {
    background: var(--surface-3);
    color: var(--text);
  }
  .seg button:disabled {
    opacity: 0.45;
  }
  .end {
    flex: none;
    max-width: 320px;
  }
  .end :global(.model) {
    justify-content: flex-end;
  }
  .pct {
    flex: none;
    display: flex;
    align-items: baseline;
    gap: 6px;
    color: var(--text-2);
  }
  .pct :global(input) {
    text-align: right;
    font-variant-numeric: tabular-nums;
  }
  .clusters {
    margin-top: 6px;
  }
  .c-row {
    display: flex;
    align-items: center;
    gap: 10px;
    min-height: 34px;
    border-bottom: 1px solid var(--line-soft);
  }
  .c-head {
    min-height: 24px;
    border-bottom-color: var(--line);
    color: var(--text-3);
    font-size: var(--fs-sm);
  }
  .cn {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-weight: 500;
  }
  .cb {
    flex: none;
    width: 46px;
    display: grid;
    place-items: center;
    align-self: stretch;
  }
  .prod {
    color: var(--err);
    font-size: var(--fs-sm);
    font-weight: 500;
  }
  .ask {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 8px 8px 8px 12px;
    margin: 6px 0;
    border-radius: var(--r-md);
    background: var(--warn-bg);
  }
  .ask > :global(.icon) {
    color: var(--warn);
  }
  .ask span {
    flex: 1;
    min-width: 0;
  }
  .more {
    margin-top: 8px;
    font-size: var(--fs-sm);
  }
  .h-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 16px;
  }
  .h-row > :global(.sel) {
    max-width: 280px;
  }
  .ns {
    padding: 12px 0 4px;
  }
  .chips {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-start;
    gap: 6px;
    margin-top: 9px;
  }
  .chip {
    height: 28px;
    padding: 0 3px 0 9px;
    border-radius: var(--r-md);
    font-size: var(--fs-md);
  }
  .chip button {
    display: grid;
    place-items: center;
    width: 20px;
    height: 20px;
    border-radius: 4px;
    color: var(--text-3);
  }
  .chip button:hover {
    background: var(--hover-2);
    color: var(--text);
  }
</style>
