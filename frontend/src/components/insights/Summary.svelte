<script lang="ts">
  import Icon from '../Icon.svelte'
  import CodeText from './CodeText.svelte'
  import SeverityMark from './SeverityMark.svelte'
  import { agoText, modelName, packLabel, type Scope } from '../../lib/insightsreport'
  import type { Finding, Pack, PackReport } from '../../lib/types'

  // The text that the AI wrote about the findings. The page says so, and
  // the text never replaces the findings: each group links to them.
  let {
    packs,
    scope,
    findings,
    now,
    onpack,
    onfinding,
  }: {
    packs: PackReport[]
    scope: Scope
    findings: Finding[]
    now: number
    onpack: (p: Pack) => void
    onfinding: (f: Finding) => void
  } = $props()

  const CONFIDENCE = {
    confirmed: 'The data of the cluster shows this cause.',
    likely: 'The data points to this cause, but does not prove it.',
    possible: 'This is only one of the possible causes.',
  }

  let shown = $derived(packs.filter((p) => p.enabled && (p.analysis?.headline || p.aiRunning || p.aiError)))
  // Read "shown" in all cases. If this value reads it only in some of them,
  // Svelte can stop the updates of "shown" when the tab changes.
  let one = $derived(shown[0] ?? null)
  let models = $derived([...new Set(shown.flatMap((p) => (p.analysis ? [modelName(p.analysis.model)] : [])))])

  // The AI can name a finding that is no longer in the report.
  function linked(ids: string[] | null): Finding[] {
    return (ids ?? []).flatMap((id) => findings.find((f) => f.id === id) ?? [])
  }
</script>

{#snippet state(p: PackReport, short = false)}
  {#if p.aiRunning}<span class="st"><span class="spinner"></span><span class="cut">{p.analysis ? 'Reading the new findings' : 'The AI reads the findings'}</span></span>
  {:else if p.aiError}<span class="st err" title={p.aiError}><Icon name="alert" size={13} /><span class="cut">{p.analysis ? 'The last AI run failed' : `The AI run failed: ${p.aiError}`}</span></span>
  {:else if p.stale}<span class="st" title="The findings changed after this text"><span class="cut">{short ? 'Findings changed' : 'The findings changed after this text.'}</span></span>
  {/if}
{/snippet}

{#snippet head(age: string)}
  <div class="p-head">
    <h3>Summary</h3>
    {#if models.length}<span class="by num">Written by AI ({models.join(', ')}{age}). Check it before you act.</span>{/if}
  </div>
{/snippet}

{#if scope === 'all' && shown.length}
  <section class="panel" aria-label="Summary">
    {@render head('')}
    {#each shown as p (p.pack)}
      <button class="line" onclick={() => onpack(p.pack)}>
        <span class="pack">{packLabel(p.pack)}</span>
        {#if p.analysis}<span class="headline" title={p.analysis.headline}>{p.analysis.headline.replaceAll('`', '')}</span>{/if}
        {@render state(p, true)}
        {#if p.analysis && !p.aiRunning && !p.aiError && !p.stale}<span class="st num">{agoText(p.analysis.at, now)}</span>{/if}
        <span class="chev"><Icon name="chevron-right" size={14} /></span>
      </button>
    {/each}
  </section>
{:else if one}
  <section class="panel" aria-label="Summary">
    {@render head(one.analysis ? `, ${agoText(one.analysis.at, now)}` : '')}
    {#if one.aiRunning || one.aiError || one.stale}<div class="now">{@render state(one)}</div>{/if}
    {#if one.analysis}
      {@const a = one.analysis}
      <div class="text selectable">
        <h4 class="big"><CodeText text={a.headline} /></h4>
        {#if a.summary}<p><CodeText text={a.summary} /></p>{/if}
      </div>
      {#each a.groups ?? [] as g, i (i)}
        {@const links = linked(g.findings)}
        <div class="group">
          <div class="g-head">
            <h4 class="selectable"><CodeText text={g.title} /></h4>
            {#if g.confidence}<span class="conf" title={CONFIDENCE[g.confidence]}>{g.confidence}</span>{/if}
          </div>
          {#if g.cause}<p class="selectable"><CodeText text={g.cause} /></p>{/if}
          {#if g.steps?.length}
            <ol class="selectable">
              {#each g.steps as s, j (j)}<li><CodeText text={s} /></li>{/each}
            </ol>
          {/if}
          {#if links.length}
            <div class="links">
              {#each links as f (f.id)}
                <button class="link" title={f.title} onclick={() => onfinding(f)}><SeverityMark severity={f.severity} size={13} /><span class="cut">{f.title}</span></button>
              {/each}
            </div>
          {/if}
        </div>
      {/each}
    {/if}
  </section>
{/if}

<style>
  .panel {
    border-radius: var(--r-lg);
    background: var(--surface);
    border: 1px solid var(--line-soft);
    overflow: hidden;
  }
  .p-head {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 12px;
    padding: 9px 16px 8px 14px;
    border-bottom: 1px solid var(--line-soft);
  }
  h3,
  h4,
  p {
    margin: 0;
  }
  h3,
  h4 {
    font-size: var(--fs-md);
    font-weight: 600;
  }
  .by {
    color: var(--text-3);
    font-size: var(--fs-sm);
  }
  .line {
    display: flex;
    align-items: center;
    gap: 12px;
    width: 100%;
    min-height: 34px;
    padding: 5px 12px 5px 14px;
    border-bottom: 1px solid var(--line-soft);
    text-align: left;
  }
  .line:last-child {
    border-bottom: 0;
  }
  .line:hover {
    background: var(--hover);
  }
  .line:focus-visible {
    box-shadow: inset 0 0 0 2px var(--accent);
  }
  .pack {
    flex: none;
    width: 62px;
    color: var(--text-2);
  }
  /* The headline gets shorter before the state of the AI does. */
  .headline {
    flex: 1 1000 auto;
    min-width: 0;
    font-weight: 500;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .st {
    flex: 0 1 auto;
    display: inline-flex;
    align-items: center;
    gap: 7px;
    min-width: 0;
    color: var(--text-3);
    font-size: var(--fs-sm);
    white-space: nowrap;
  }
  .st.err {
    color: var(--warn);
  }
  .st .spinner {
    width: 12px;
    height: 12px;
  }
  .cut {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .chev {
    margin-left: auto;
    color: var(--text-3);
  }

  .text,
  .group {
    display: flex;
    flex-direction: column;
    gap: 4px;
    padding: 11px 16px 12px 14px;
    border-bottom: 1px solid var(--line-soft);
  }
  .text:last-child,
  .group:last-child,
  .now:last-child {
    border-bottom: 0;
  }
  .now {
    display: flex;
    padding: 7px 14px;
    border-bottom: 1px solid var(--line-soft);
  }
  .big {
    font-size: var(--fs-lg);
    font-weight: 620;
  }
  p,
  ol {
    max-width: 86ch;
    color: var(--text-2);
    overflow-wrap: anywhere;
  }
  .g-head {
    display: flex;
    align-items: baseline;
    gap: 8px;
  }
  .conf {
    flex: none;
    padding: 0 6px;
    border-radius: 5px;
    background: var(--surface-2);
    color: var(--text-2);
    font-size: var(--fs-xs);
    line-height: 17px;
  }
  ol {
    margin: 2px 0 0;
    padding-left: 20px;
    color: var(--text);
  }
  li {
    padding: 1px 0;
  }
  li::marker {
    color: var(--text-3);
    font-variant-numeric: tabular-nums;
  }
  .links {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    margin-top: 6px;
  }
  .link {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    max-width: 100%;
    height: 24px;
    padding: 0 8px;
    border-radius: var(--r-sm);
    border: 1px solid var(--line);
    color: var(--text-2);
    font-size: var(--fs-sm);
  }
  .link:hover {
    background: var(--hover-2);
    color: var(--text);
  }
</style>
