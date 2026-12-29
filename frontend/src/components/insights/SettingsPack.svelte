<script lang="ts">
  import { untrack } from 'svelte'
  import SettingsModel from './SettingsModel.svelte'
  import SettingsSelect from './SettingsSelect.svelte'
  import SettingsText from './SettingsText.svelte'
  import WatchNamespaces from './WatchNamespaces.svelte'
  import { insights, type PACKS } from '../../lib/insights.svelte'
  import { app } from '../../lib/state.svelte'
  import type { PackSettings } from '../../lib/types'

  // The settings of one pack: the defaults (scope is empty), or the changes
  // of one cluster. The parent makes a new component for another scope. The
  // text field saves when it goes away, and it must then save to the scope
  // that it had.
  let { pack, scope }: { pack: (typeof PACKS)[number]; scope: string } = $props()
  const ctx = untrack(() => scope)
  const id = untrack(() => pack.id)

  let base = $derived(app.settings.insights.packs[id])
  let over = $derived(ctx ? insights.cluster(ctx).packs?.[id] : undefined)
  let cur = $derived(ctx ? insights.pack(ctx, id) : base)

  // This also runs while the component goes away, so it reads the settings
  // and not the derived values.
  function set<K extends keyof PackSettings>(key: K, v: PackSettings[K]) {
    const defaults = app.settings.insights.packs[id]
    if (!ctx) {
      defaults[key] = v
      app.saveSettings()
      return
    }
    // The cluster keeps only what is different from the default.
    const packs = { ...insights.cluster(ctx).packs }
    const next: Partial<PackSettings> = { ...packs[id] }
    if (v === defaults[key]) delete next[key]
    else next[key] = v
    if (Object.keys(next).length) packs[id] = next
    else delete packs[id]
    insights.setCluster(ctx, { packs: Object.keys(packs).length ? packs : undefined })
  }

  function every(min: number): string {
    if (min % 60) return `${min} ${min === 1 ? 'minute' : 'minutes'}`
    const h = min / 60
    return `${h} ${h === 1 ? 'hour' : 'hours'}`
  }
  // What only the user knows about the cluster.
  const EXAMPLES: Record<string, string> = {
    ops: 'We use Karpenter, so new nodes are normal. Ignore the namespace sandbox.',
    apps: 'The errors of the test client in shop are normal.',
    security: 'The agents in the namespace monitoring must run as privileged.',
    capacity: 'We keep 30% of the CPU free for the evening.',
    upgrade: 'We upgrade in March. Tell us only what blocks it.',
  }

  let intervals = $derived([...new Set([1, 5, 15, 30, 60, 360, 1440, cur.intervalMin])].sort((a, b) => a - b).map((m) => ({ value: String(m), label: every(m) })))
</script>

{#snippet origin(key: keyof PackSettings, what: string, quiet = false)}
  {#if ctx}
    {#if over?.[key] !== undefined}
      <span class="changed">Changed</span><button class="reset" aria-label="Reset {what} of {pack.label} to the default" onclick={() => set(key, base[key])}>Reset</button>
    {:else if !quiet}
      <span class="default">Default</span>
    {/if}
  {/if}
{/snippet}

<div class="pack" class:off={!cur.enabled}>
  <input type="checkbox" id="pack-{id}" checked={cur.enabled} onchange={(e) => set('enabled', e.currentTarget.checked)} />
  <div class="main">
    <div class="name"><label for="pack-{id}">{pack.label}</label>{@render origin('enabled', 'the switch', true)}</div>
    <p>{pack.about}</p>
    {#if cur.enabled}
      {#if id === 'apps'}
        <div class="f ns">
          <span class="l">Namespaces to watch</span>
          {#if ctx}<WatchNamespaces {ctx} />
          {:else}<span class="muted">Each cluster has its own list. Select a cluster above, or use the Apps tab of its Insights page. With no namespace, Bunting reads no logs.</span>{/if}
        </div>
      {/if}
      <div class="fields">
        <div class="f">
          <span class="l">Check every {@render origin('intervalMin', 'the interval')}</span>
          <SettingsSelect label="Interval of {pack.label}" options={intervals} value={String(cur.intervalMin)} onchange={(v) => set('intervalMin', +v)} />
        </div>
        <div class="f">
          <span class="l">Model {@render origin('model', 'the model')}</span>
          <SettingsModel label="Model for {pack.label}" fallback={app.settings.insights.model} value={cur.model} onchange={(v) => set('model', v)} />
        </div>
      </div>
      <div class="f">
        <span class="l">Your instructions for the AI {@render origin('instructions', 'the instructions')}</span>
        <SettingsText
          label="Instructions for {pack.label}"
          placeholder="For example: {EXAMPLES[id]}"
          multiline
          value={cur.instructions}
          oncommit={(v) => set('instructions', v)} />
      </div>
    {/if}
  </div>
</div>

<style>
  .pack {
    display: flex;
    align-items: flex-start;
    gap: 10px;
    padding: 12px 0 14px;
    border-bottom: 1px solid var(--line-soft);
  }
  .pack > input {
    flex: none;
    margin: 3px 0 0;
  }
  .main {
    flex: 1;
    min-width: 0;
  }
  .name {
    display: flex;
    align-items: baseline;
    gap: 7px;
  }
  .name label {
    font-weight: 620;
  }
  .off .name label {
    color: var(--text-2);
  }
  p {
    margin: 1px 0 0;
    color: var(--text-3);
    font-size: var(--fs-sm);
  }
  .fields {
    display: flex;
    flex-wrap: wrap;
    gap: 10px 22px;
    margin: 10px 0;
  }
  .f {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 4px;
    min-width: 0;
  }
  .ns {
    margin-top: 10px;
  }
  .ns .muted {
    color: var(--text-3);
    font-size: var(--fs-sm);
  }
  .f > :global(.wrap) {
    align-self: stretch;
  }
  .l {
    display: inline-flex;
    align-items: baseline;
    gap: 7px;
    color: var(--text-2);
    font-size: var(--fs-sm);
  }
  .default,
  .changed,
  .reset {
    font-size: var(--fs-xs);
  }
  .default {
    color: var(--text-3);
  }
  .changed {
    color: var(--text);
    font-weight: 560;
  }
  .reset {
    color: var(--accent);
  }
  .reset:hover {
    text-decoration: underline;
  }
</style>
