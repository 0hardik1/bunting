<script lang="ts">
  import { untrack } from 'svelte'
  import Icon from '../Icon.svelte'
  import Markdown, { indexOf } from './Markdown.svelte'
  import { copyText } from '../../lib/api'
  import { plural } from '../../lib/format'
  import { app } from '../../lib/state.svelte'
  import { cleanText, stepText } from '../../lib/markdown'
  import type { ChatEntry } from '../../lib/insights.svelte'
  import { modelLabel } from './SettingsModel.svelte'

  // One answer of the AI. busy: the answer still arrives. onretry is there
  // when the question can be sent again.
  let { entry, ctx, busy, onretry }: { entry: ChatEntry; ctx: string; busy: boolean; onretry?: () => void } = $props()

  let steps = $derived(entry.steps ?? [])
  let open = $state(false)
  let copied = $state(false)

  // The AI can read more after it started to write. The view then shows
  // the step below the text, until more text arrives.
  let reading = $derived(entry.text.length === steps.at(-1)?.at)

  // A long search has many steps. While it runs, only the last ones are of
  // interest.
  const LAST = 5
  let earlier = $derived(Math.max(0, steps.length - LAST))

  let kinds = $derived.by(() => {
    const list = app.clusters[ctx]?.kinds ?? []
    return untrack(() => indexOf(list))
  })

  function copy() {
    copyText(cleanText(entry.text))
    copied = true
    setTimeout(() => (copied = false), 1200)
  }
</script>

{#snippet step(s: { tool: string; detail: string }, now: boolean)}
  <li class:now><span class="dot" class:pulse={now}></span><span class="st">{stepText(s.tool, s.detail, kinds)}</span></li>
{/snippet}

<div class="answer">
  {#if busy && !entry.text && steps.length}
    <ul class="steps selectable">
      {#if earlier}<li class="more">{plural(earlier, 'earlier step')}</li>{/if}
      {#each steps.slice(earlier) as s, i (earlier + i)}{@render step(s, earlier + i === steps.length - 1)}{/each}
    </ul>
  {:else if steps.length}
    <button class="sum" aria-expanded={open} onclick={() => (open = !open)}>
      <Icon name={open ? 'chevron-down' : 'chevron-right'} size={12} />Read {plural(steps.length, 'thing')}
    </button>
    {#if open}
      <ul class="steps in selectable">{#each steps as s, i (i)}{@render step(s, false)}{/each}</ul>
    {/if}
  {/if}

  <!-- A stopped answer also has no end: the last name in it can be cut. -->
  {#if entry.text}<Markdown text={entry.text} {ctx} open={busy || !!entry.stopped || !!entry.error} />{/if}

  {#if busy && !entry.text && !steps.length}
    <ul class="steps"><li class="now"><span class="dot pulse"></span><span class="st">Working</span></li></ul>
  {:else if busy && entry.text && reading}
    <ul class="steps selectable">{@render step(steps[steps.length - 1], true)}</ul>
  {/if}

  {#if entry.stopped}
    <p class="stopped">{entry.text ? 'You stopped this answer. It is not complete.' : 'You stopped this answer.'}</p>
  {/if}

  {#if entry.error}
    <div class="error" role="alert">
      <Icon name="alert" size={15} />
      <div>
        <p class="selectable">{entry.error}</p>
        {#if onretry}<button class="btn" onclick={onretry}><Icon name="refresh" size={13} />Try again</button>{/if}
      </div>
    </div>
  {/if}

  {#if !busy && entry.text}
    <div class="foot">
      <button onclick={copy}><Icon name={copied ? 'check' : 'copy'} size={13} />{copied ? 'Copied' : 'Copy answer'}</button>
      {#if entry.model}<span title={entry.model}>{modelLabel(entry.model)}</span>{/if}
    </div>
  {/if}
</div>

<style>
  .answer {
    display: flex;
    flex-direction: column;
    align-items: stretch;
    gap: 8px;
  }
  .steps {
    display: flex;
    flex-direction: column;
    gap: 3px;
    margin: 0;
    padding: 0;
    list-style: none;
    color: var(--text-3);
    font-size: var(--fs-sm);
  }
  .steps li {
    display: flex;
    align-items: baseline;
    gap: 9px;
    min-width: 0;
  }
  .steps .more {
    padding-left: 15px;
  }
  .steps.in {
    padding-left: 3px;
  }
  .steps .now {
    color: var(--text-2);
  }
  .st {
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .steps .dot {
    width: 5px;
    height: 5px;
    margin: 0 0.5px;
    transform: translateY(-2px);
  }
  .steps .now .dot {
    background: var(--accent);
    animation-duration: 1.6s;
  }
  .sum {
    align-self: flex-start;
    display: inline-flex;
    align-items: center;
    gap: 4px;
    margin-left: -3px;
    padding: 1px 6px 1px 1px;
    border-radius: 4px;
    color: var(--text-3);
    font-size: var(--fs-sm);
  }
  .sum:hover {
    background: var(--hover-2);
    color: var(--text-2);
  }
  .stopped {
    margin: 0;
    color: var(--text-3);
    font-size: var(--fs-sm);
  }
  .error {
    display: flex;
    gap: 9px;
    padding: 9px 11px 10px;
    border-radius: var(--r-md);
    background: var(--err-bg);
  }
  .error > :global(.icon) {
    margin-top: 2px;
    color: var(--err);
  }
  .error > div {
    min-width: 0;
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 8px;
  }
  .error p {
    margin: 0;
    overflow-wrap: anywhere;
  }
  .foot {
    display: flex;
    align-items: center;
    gap: 8px;
    margin: -2px 0 0 -6px;
    color: var(--text-3);
    font-size: var(--fs-xs);
  }
  .foot button {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 22px;
    padding: 0 6px;
    border-radius: 4px;
  }
  .foot button:hover {
    background: var(--hover-2);
    color: var(--text);
  }
</style>
