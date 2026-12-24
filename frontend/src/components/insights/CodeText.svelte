<script lang="ts">
  import { codeParts } from '../../lib/insightsreport'

  // Text from the checks or the AI. Names in backticks become code. There
  // is no HTML from the text.
  let { text }: { text: string } = $props()
</script>

{#each codeParts(text) as p, i (i)}{#if p.code}<code>{p.text}</code>{:else}{p.text}{/if}{/each}

<style>
  code {
    padding: 0 4px;
    border-radius: 4px;
    background: var(--surface-2);
    font-family: var(--font-mono);
    font-size: 0.92em;
    overflow-wrap: anywhere;
  }
</style>
