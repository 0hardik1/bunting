<script lang="ts">
  import JsonTree from './JsonTree.svelte'
  import { copyText } from '../lib/api'
  import { countRows, toJson } from '../lib/json'
  import { FIRST_CHILDREN, type TreeState } from '../lib/jsontree.svelte'
  import { OPEN_TEXT_CHARS, lineText, lineValue, type LogRecord } from '../lib/logparse'

  // The open part of a log line: all fields of the line as a tree, or all
  // of the text if the line has no fields. With onask, the user can ask the
  // AI about the line.
  let { r, tree, onfilter, onask }: { r: LogRecord; tree: TreeState; onfilter: (text: string) => void; onask?: () => void } = $props()

  // "Expand all" opens all nodes only if the tree then has fewer rows than
  // this. For a larger document it opens two levels, and the user opens
  // the nodes that are of interest.
  const EXPAND_ROWS = 4000

  // The record keeps only the text of the line. The document is parsed
  // here, while the line is open and in view.
  let value = $derived(lineValue(r))

  let copied = $state('')
  function copy(what: 'line' | 'json') {
    copyText(what === 'json' ? toJson(value) : r.text)
    copied = what
    setTimeout(() => (copied = ''), 1200)
  }

  function expandAll() {
    tree.setAll(true, countRows(value, EXPAND_ROWS, FIRST_CHILDREN) < EXPAND_ROWS ? Infinity : 2)
  }
</script>

<div class="detail">
  <div class="bar">
    {#if value}
      <button onclick={expandAll} title="Open all objects and lists. For a very large document, this opens two levels.">Expand all</button>
      <button onclick={() => tree.setAll(false)}>Collapse all</button>
      <button onclick={() => copy('json')}>{copied === 'json' ? 'Copied' : 'Copy JSON'}</button>
    {/if}
    <button onclick={() => copy('line')}>{copied === 'line' ? 'Copied' : 'Copy line'}</button>
    {#if onask}<button onclick={onask} title="Put this line in the chat. It goes out only when you send your question.">Ask about this line</button>{/if}
    {#if r.cut}<span class="warn">This line was longer than 1 MB. Bunting has only the first part of it.</span>{/if}
  </div>
  {#if value}
    <div class="tree selectable"><JsonTree {value} {tree} {onfilter} /></div>
  {:else}
    <pre class="text selectable">{lineText(r)}</pre>
    {#if r.text.length > OPEN_TEXT_CHARS}
      <div class="warn">{(r.text.length - OPEN_TEXT_CHARS).toLocaleString()} more characters are not shown. "Copy line" copies all of the line.</div>
    {/if}
  {/if}
</div>

<style>
  .detail {
    margin: 3px 0 7px 22px;
    padding: 6px 10px 8px;
    border-radius: 6px;
    background: var(--surface);
    border: 1px solid var(--line-soft);
    white-space: normal;
    cursor: default;
  }
  /* Without line wrap, the tree is as wide as its longest value. */
  :global(.logs:not(.wrap)) .detail {
    width: max-content;
    min-width: 420px;
  }
  .bar {
    display: flex;
    align-items: center;
    gap: 4px;
    margin: 0 0 4px -4px;
    font-family: var(--font-ui);
    font-size: var(--fs-xs);
  }
  .bar button {
    padding: 1px 6px;
    border-radius: 4px;
    color: var(--text-2);
  }
  .bar button:hover {
    background: var(--hover-2);
    color: var(--text);
  }
  .warn {
    color: var(--warn);
    font-family: var(--font-ui);
    font-size: var(--fs-xs);
    margin-left: 6px;
  }
  .text {
    margin: 0;
    font: inherit;
    color: var(--text);
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    max-width: 160ch;
  }
</style>
