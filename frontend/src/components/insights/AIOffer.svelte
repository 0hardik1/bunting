<script lang="ts">
  import Icon from '../Icon.svelte'
  import { insights } from '../../lib/insights.svelte'
  import { app } from '../../lib/state.svelte'

  // Says what the AI adds and what goes out, before the user turns it on.
  // Nothing goes to Anthropic for a cluster before this click.
  let { ctx, onlater }: { ctx: string; onlater: () => void } = $props()

  let logs = $state(false)
  let looking = $state(false)
  let name = $derived(app.displayName(ctx))
  let ai = $derived(insights.ai)
  let byKey = $derived(app.settings.insights.auth === 'apiKey')
  let problem = $derived.by(() => {
    if (!ai) return ''
    if (!ai.available) return 'missing'
    if (byKey) return ai.hasApiKey ? '' : 'key'
    return ai.signedIn ? '' : 'login'
  })

  async function look() {
    looking = true
    await insights.loadAI(true)
    looking = false
  }
</script>

<section class="offer" aria-label="AI for {name}">
  <h3>AI is off for {name}</h3>
  <p>
    The checks on this page work without AI. With AI, Claude also groups the findings by cause, suggests what to do first, and answers questions in a chat. It can only
    read: it cannot change the cluster.
  </p>
  <dl>
    <dt>Goes to Anthropic</dt>
    <dd>
      Names, status, events and configuration of the objects. The values of ConfigMaps and environment variables are hidden first. The values of Secrets never go
      out.{logs ? ' The AI can also read pod logs, and logs can have personal data.' : ''}
    </dd>
    <dt>Account</dt>
    <dd>{byKey ? 'Your own API key (ANTHROPIC_API_KEY). Anthropic bills the use to it.' : 'Your own Claude Code sign-in. The use counts against the limits of your plan.'}</dd>
  </dl>
  {#if app.isProduction(ctx)}
    <p class="prod"><Icon name="alert" size={14} /><span>{name} is a production cluster. Make sure that your company permits this.</span></p>
  {/if}

  {#if problem}
    <div class="problem">
      {#if problem === 'missing'}
        <strong>Bunting did not find Claude Code on this Mac.</strong>
        <span>Install it from <span class="mono selectable">claude.com/claude-code</span>, sign in one time, then look again.</span>
      {:else if problem === 'key'}
        <strong>There is no ANTHROPIC_API_KEY in your login shell.</strong>
        <span>Set the variable, or use the sign-in of Claude Code in the settings.</span>
      {:else}
        <strong>Claude Code is not signed in.</strong>
        <span>Run <span class="mono selectable">claude auth login</span> in a terminal, then look again.</span>
      {/if}
      {#if ai?.error}<span class="muted selectable">{ai.error}</span>{/if}
    </div>
    <div class="act">
      <button class="btn" disabled={looking} onclick={look}>{#if looking}<span class="spinner"></span>{/if}Look again</button>
      {#if problem === 'key'}<button class="btn" onclick={() => insights.openSettings(ctx)}>Open settings</button>{/if}
      <button class="btn ghost" onclick={onlater}>Not now</button>
    </div>
  {:else}
    <div class="act">
      <button class="btn primary" disabled={!ai} onclick={() => insights.setCluster(ctx, { ai: true, logs })}>Turn on AI for {name}</button>
      <button class="btn ghost" onclick={onlater}>Not now</button>
      <label class="logs"><input type="checkbox" bind:checked={logs} />Also let the AI read pod logs</label>
    </div>
  {/if}
</section>

<style>
  .offer {
    display: flex;
    flex-direction: column;
    gap: 7px;
    padding: 12px 16px 14px;
    border-radius: var(--r-lg);
    border: 1px solid var(--line);
  }
  h3,
  p,
  dl,
  dd {
    margin: 0;
  }
  h3 {
    font-size: var(--fs-md);
    font-weight: 600;
    overflow-wrap: anywhere;
  }
  p,
  dd {
    max-width: 110ch;
    color: var(--text-2);
  }
  dl {
    display: grid;
    grid-template-columns: max-content minmax(0, 1fr);
    gap: 2px 16px;
  }
  dt {
    color: var(--text-3);
  }
  .prod {
    display: flex;
    gap: 7px;
    color: var(--warn);
    overflow-wrap: anywhere;
  }
  .prod :global(.icon) {
    margin-top: 2px;
  }
  .problem {
    display: flex;
    flex-direction: column;
    gap: 2px;
    padding: 9px 12px;
    border-radius: var(--r-md);
    background: var(--surface);
    color: var(--text-2);
  }
  .problem strong {
    color: var(--text);
    font-weight: 560;
  }
  .problem .muted {
    font-size: var(--fs-sm);
  }
  .act {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
    margin-top: 4px;
  }
  .btn {
    max-width: 100%;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .btn:disabled {
    opacity: 0.45;
  }
  .logs {
    display: inline-flex;
    align-items: center;
    gap: 7px;
    margin-left: 6px;
    color: var(--text-2);
  }
  .logs input {
    margin: 0;
  }
</style>
