<script lang="ts" module>
  import { kindIndex, type KindIndex } from '../../lib/markdown'
  import type { Kind } from '../../lib/types'

  // All answers of a cluster use the same index of its kinds.
  const indexes = new WeakMap<Kind[], KindIndex>()
  export function indexOf(kinds: Kind[]): KindIndex {
    let x = indexes.get(kinds)
    if (!x) indexes.set(kinds, (x = kindIndex(kinds)))
    return x
  }
</script>

<script lang="ts">
  import { untrack } from 'svelte'
  import ChatCode from './ChatCode.svelte'
  import { app } from '../../lib/state.svelte'
  import { parseMarkdown, parseObjectRef, type Block, type Inline, type MarkdownDoc, type ObjectLink } from '../../lib/markdown'

  // Shows a Markdown text from the AI. The text is not safe (see
  // lib/markdown.ts), so this file must never use {@html}, an img element
  // or an href. The only links are the ones to objects of this cluster.
  // open tells that more text will arrive.
  let { text, ctx, open = false }: { text: string; ctx: string; open?: boolean } = $props()

  // The parser continues from its last result. The blocks that did not
  // change are the same objects, so only the end of the answer renders
  // again for each new part.
  let doc: MarkdownDoc | undefined
  let blocks = $derived((doc = parseMarkdown(text, open, doc)).blocks)

  const none: Kind[] = []
  let kinds = $derived.by(() => {
    const list = app.clusters[ctx]?.kinds ?? none
    return untrack(() => indexOf(list))
  })

  function go(r: ObjectLink) {
    // The end of a text selection is also a click.
    if (window.getSelection()?.toString()) return
    app.openObject(ctx, r.kind.key, r.namespace, r.name)
  }
</script>

{#snippet code(k: { v: string; open?: boolean })}
  {@const r = k.open ? null : parseObjectRef(k.v, kinds)}
  {#if r}<span
      class="code ref"
      role="link"
      tabindex="0"
      title="Open {r.kind.kind} {r.name}"
      onclick={() => go(r)}
      onkeydown={(e) => e.key === 'Enter' && go(r)}>{k.v}</span
    >{:else}<code class="code">{k.v}</code>{/if}
{/snippet}

{#snippet inline(list: Inline[])}
  {#each list as k, i (i)}{#if k.t === 'text'}{k.v}{:else if k.t === 'code'}{@render code(k)}{:else if k.t === 'br'}<br />{:else if k.t === 'strong'}<strong
        >{@render inline(k.kids)}</strong
      >{:else if k.t === 'em'}<em>{@render inline(k.kids)}</em>{:else if k.t === 'del'}<del>{@render inline(k.kids)}</del>{:else if k.t === 'link'}{#if k.kids.length}{@render inline(
          k.kids,
        )}{' '}<span class="url">({k.url})</span>{:else}<span class="url">{k.url}</span>{/if}{:else if k.t === 'image'}<span class="url">[image: {k.alt || 'no text'}] {k.url}</span>{/if}{/each}
{/snippet}

{#snippet items(list: Block[])}
  {#each list as b, i (i)}
    {#if b.t === 'p'}
      <p>{@render inline(b.kids)}</p>
    {:else if b.t === 'h'}
      <!-- The panel has the first two levels: its title and the message. -->
      <svelte:element this={`h${Math.min(b.level + 2, 6)}`} class="h" class:big={b.level < 3}>{@render inline(b.kids)}</svelte:element>
    {:else if b.t === 'code'}
      <ChatCode text={b.text} lang={b.lang} open={b.open} />
    {:else if b.t === 'quote'}
      <blockquote>{@render items(b.kids)}</blockquote>
    {:else if b.t === 'list'}
      <svelte:element this={b.ordered ? 'ol' : 'ul'} class="list" class:loose={b.loose} start={b.ordered && b.start !== 1 ? b.start : undefined}>
        {#each b.items as it, j (j)}
          <li class:task={it.task}>
            {#if it.task}<span class="box" class:done={it.task === 'done'} role="img" aria-label={it.task === 'done' ? 'Done' : 'Not done'}></span>{/if}
            {@render items(it.kids)}
          </li>
        {/each}
      </svelte:element>
    {:else if b.t === 'table'}
      <!-- The keyboard can scroll the table only if it can have the focus. -->
      <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
      <div class="tbl" role="region" aria-label="Table" tabindex="0">
        <table>
          <thead>
            <tr>{#each b.head as c, j (j)}<th style:text-align={b.align[j]}><div>{@render inline(c)}</div></th>{/each}</tr>
          </thead>
          <tbody>
            {#each b.rows as r, y (y)}
              <tr>{#each r as c, j (j)}<td style:text-align={b.align[j]}><div>{@render inline(c)}</div></td>{/each}</tr>
            {/each}
          </tbody>
        </table>
      </div>
    {:else}
      <hr />
    {/if}
  {/each}
{/snippet}

<div class="md selectable">{@render items(blocks)}</div>

<style>
  .md {
    line-height: 1.5;
    overflow-wrap: anywhere;
  }
  .md :global(> *) {
    margin: 0 0 9px;
  }
  .md :global(> *:last-child) {
    margin-bottom: 0;
  }
  p,
  .h {
    margin: 0 0 9px;
  }
  .h {
    margin-top: 16px;
    font-size: var(--fs-md);
    font-weight: 620;
  }
  .md > .h:first-child {
    margin-top: 0;
  }
  .h.big {
    font-size: 14px;
  }
  strong {
    font-weight: 620;
  }
  del {
    color: var(--text-3);
  }
  .code {
    padding: 1px 4px;
    border-radius: 4px;
    background: var(--surface-2);
    font-family: var(--font-mono);
    font-size: 0.9em;
    -webkit-box-decoration-break: clone;
    box-decoration-break: clone;
  }
  .code.ref {
    color: var(--accent);
    background: var(--selected);
    cursor: pointer;
  }
  .code.ref:hover {
    text-decoration: underline;
  }
  .url {
    color: var(--text-3);
    font-family: var(--font-mono);
    font-size: 0.88em;
  }
  blockquote {
    margin: 0 0 9px;
    padding: 1px 0 1px 11px;
    border-left: 2px solid var(--line);
    color: var(--text-2);
  }
  blockquote > :global(*:last-child),
  li > :global(*:last-child) {
    margin-bottom: 0;
  }
  .list {
    margin: 0 0 9px;
    padding-left: 20px;
  }
  ul.list {
    padding-left: 17px;
  }
  li {
    margin-bottom: 3px;
  }
  .loose > li {
    margin-bottom: 9px;
  }
  .list > li:last-child {
    margin-bottom: 0;
  }
  li::marker {
    color: var(--text-3);
    font-variant-numeric: tabular-nums;
  }
  li > :global(*) {
    margin-bottom: 5px;
  }
  li > .list {
    margin-top: 3px;
  }
  li.task {
    position: relative;
    list-style: none;
  }
  .box {
    position: absolute;
    top: 4px;
    left: -17px;
    width: 11px;
    height: 11px;
    border: 1.5px solid var(--dim);
    border-radius: 3px;
  }
  .box.done {
    border-color: var(--ok);
    background: var(--ok);
  }
  .box.done::after {
    content: '';
    position: absolute;
    left: 2px;
    top: -0.5px;
    width: 3px;
    height: 6px;
    border: solid var(--bg);
    border-width: 0 1.5px 1.5px 0;
    transform: rotate(42deg);
  }
  .tbl {
    margin: 0 0 9px;
    border: 1px solid var(--line);
    border-radius: var(--r-md);
    overflow-x: auto;
  }
  table {
    width: 100%;
    border-collapse: collapse;
    font-size: var(--fs-sm);
  }
  th,
  td {
    padding: 5px 10px;
    border-bottom: 1px solid var(--line-soft);
    text-align: left;
    vertical-align: top;
  }
  th {
    border-bottom-color: var(--line);
    color: var(--text-3);
    font-weight: 500;
    white-space: nowrap;
  }
  tbody tr:last-child td {
    border-bottom: 0;
  }
  /* A cell is as wide as its text, up to a limit. A wide table then scrolls
     sideways, and its names do not break into short pieces. */
  th div,
  td div {
    display: inline-block;
    width: max-content;
    max-width: 250px;
    text-align: inherit;
    vertical-align: top;
  }
  hr {
    height: 1px;
    margin: 14px 0;
    border: 0;
    background: var(--line);
  }
</style>
