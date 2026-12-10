<script lang="ts">
  import Self from './JsonTree.svelte'
  import Icon from './Icon.svelte'
  import { copyText } from '../lib/api'
  import { embeddedJson, toJson } from '../lib/json'
  import { FIRST_CHILDREN, PATH_SEP, brief, filterTextOf, kindOf, type TreeState } from '../lib/jsontree.svelte'

  // A JSON document as a tree. The user can open and close each object and
  // array, and see all of a long text. A text that holds a JSON document
  // (a request body, an annotation) shows as the tree of that document.
  //
  // The document can come from a log line, thus it is not trusted and it
  // can be large. All of it is shown as text (no HTML), a node shows only
  // its first children until the user asks for more, and a long text is cut.
  let {
    value,
    name,
    path = '',
    depth = 0,
    tree,
    onfilter,
  }: {
    value: unknown
    // The key or the index of this node. The root has none: it shows only
    // its children.
    name?: string | number
    path?: string
    depth?: number
    tree: TreeState
    // Called with a text for the log filter that finds this value.
    onfilter?: (text: string) => void
  } = $props()

  // The step of "Show more".
  const STEP = 500
  // A text is cut after this number of characters.
  const TEXT = 240
  const TEXT_OPEN = 100_000
  const INDENT = 16

  let root = $derived(name === undefined)
  // The document that a text holds. Not all texts that start with a brace
  // are JSON, so the text is parsed: only a correct document is a tree.
  let doc = $derived(typeof value === 'string' ? embeddedJson(value) : undefined)
  const rawKey = $derived(path + PATH_SEP + PATH_SEP + 'r')
  // The user asked for the text of a document, not its tree.
  let asText = $derived(doc !== undefined && tree.flag(rawKey))
  // What the node shows: the value, or the document in a text.
  let shown = $derived<unknown>(doc !== undefined && !asText ? doc : value)
  let kind = $derived(kindOf(shown))
  let box = $derived(kind === 'object' || kind === 'array')
  let keys = $derived(kind === 'object' ? Object.keys(shown as object) : null)
  let size = $derived(kind === 'array' ? (shown as unknown[]).length : (keys?.length ?? 0))
  let open = $derived(box && size > 0 && (root || tree.isOpen(path, depth, depth <= 1 && size <= 8)))
  let limit = $derived(open ? tree.count(path, FIRST_CHILDREN) : 0)
  let inside = $derived(root ? depth : depth + 1)
  // The children that are in view.
  let someKeys = $derived(keys && open ? (limit < size ? keys.slice(0, limit) : keys) : [])
  let someItems = $derived(kind === 'array' && open ? (limit < size ? (shown as unknown[]).slice(0, limit) : (shown as unknown[])) : [])
  const child = (k: string) => (shown as Record<string, unknown>)[k]

  let peek = $derived.by(() => {
    const parts: string[] = []
    let used = 0
    for (let i = 0; i < size && i < 4 && used < 56; i++) {
      const s = keys ? `${keys[i]}: ${brief((shown as Record<string, unknown>)[keys[i]])}` : brief((shown as unknown[])[i])
      parts.push(s)
      used += s.length + 2
    }
    return parts.join(', ') + (size > parts.length ? ', …' : '')
  })

  // A text value.
  let text = $derived(kind === 'string' ? (value as string) : '')
  let firstBreak = $derived(text.indexOf('\n'))
  let long = $derived(text.length > TEXT || firstBreak >= 0)
  let short = $derived(long ? text.slice(0, firstBreak >= 0 && firstBreak < TEXT ? firstBreak : TEXT) : text)
  let lines = $derived.by(() => {
    let n = 1
    for (let i = firstBreak; i >= 0 && n < 10000; i = text.indexOf('\n', i + 1)) n++
    return n
  })
  const textKey = $derived(path + PATH_SEP + PATH_SEP + 't')
  let textOpen = $derived(long && tree.flag(textKey))

  let copied = $state(false)
  function copy() {
    // A text that shows as a tree is copied as the text that the line has.
    copyText(typeof value === 'string' ? value : box ? toJson(value) : String(value))
    copied = true
    setTimeout(() => (copied = false), 1200)
  }
</script>

{#if !root}
  <div class="jr" style:padding-left="{depth * INDENT}px">
    {#if box && size > 0}<button class="tw" aria-expanded={open} title={open ? 'Close' : 'Open'} onclick={() => tree.setOpen(path, !open)}
        ><Icon name={open ? 'chevron-down' : 'chevron-right'} size={11} /></button
      >{:else}<span class="tw"></span>{/if}<span class="k" class:idx={typeof name === 'number'}>{name}</span><span class="p">:{' '}</span>{#if box}<span class="p"
        >{kind === 'array' ? (size ? `[${size}]` : '[]') : size ? `{${size}}` : '{}'}</span
      >{#if doc !== undefined}<button class="pill on" title="This value is a text that holds a JSON document. Click to see the text." onclick={() => tree.setFlag(rawKey, true)}>JSON</button
        >{/if}{#if !open && size > 0}<span class="peek">{' '}{peek}</span>{/if}{:else if kind === 'string'}{#if !textOpen}<span class="s">"{short}{long ? '…' : ''}"</span>{/if}{#if long}<button class="pill" title={textOpen ? 'Show less' : 'Show all of the text'} onclick={() => tree.setFlag(textKey, !textOpen)}
          >{textOpen ? 'less' : lines > 1 ? `${lines.toLocaleString()} lines` : `+${(text.length - short.length).toLocaleString()} chars`}</button
        >{/if}{#if doc !== undefined}<button class="pill" title="This text is a JSON document. Click to see it as a tree." onclick={() => tree.setFlag(rawKey, false)}>JSON</button
        >{/if}{:else}<span class={kind === 'number' ? 'n' : 'b'}>{String(value)}</span>{/if}<span class="acts"
      >{#if !box && onfilter}<button title="Show only the lines that have this value" onclick={() => onfilter(filterTextOf(value))}><Icon name="filter" size={11} /></button
        >{/if}<button title={box && doc === undefined ? 'Copy as JSON' : 'Copy the value'} onclick={copy}><Icon name={copied ? 'check' : 'copy'} size={11} /></button></span>
  </div>
  {#if textOpen}
    <pre class="blk" style:margin-left="{depth * INDENT + 14}px">{text.length > TEXT_OPEN ? text.slice(0, TEXT_OPEN) : text}</pre>
    {#if text.length > TEXT_OPEN}
      <div class="jr dim" style:padding-left="{depth * INDENT + 14}px">{(text.length - TEXT_OPEN).toLocaleString()} more characters are not shown. Copy the value to get all of it.</div>
    {/if}
  {/if}
{/if}
{#if open}
  {#if keys}
    {#each someKeys as k (k)}
      <Self value={child(k)} name={k} path={path + PATH_SEP + k} depth={inside} {tree} {onfilter} />
    {/each}
  {:else}
    {#each someItems as v, i}
      <Self value={v} name={i} path={path + PATH_SEP + i} depth={inside} {tree} {onfilter} />
    {/each}
  {/if}
  {#if size > limit}
    <div class="jr" style:padding-left="{inside * INDENT + 14}px">
      <button class="pill first" onclick={() => tree.setCount(path, limit + STEP)}
        >Show {Math.min(STEP, size - limit).toLocaleString()} more</button
      ><span class="dim">{(size - limit).toLocaleString()} of {size.toLocaleString()} are not shown</span>
    </div>
  {/if}
{/if}

<style>
  .jr {
    min-height: 1.55em;
    border-radius: 3px;
    overflow-wrap: anywhere;
  }
  /* Without line wrap, each node is one line. */
  :global(.logs:not(.wrap)) .jr {
    white-space: nowrap;
  }
  .s {
    white-space: pre-wrap;
  }
  :global(.logs:not(.wrap)) .s {
    white-space: pre;
  }
  .jr:hover {
    background: var(--hover);
  }
  .tw {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 14px;
    height: 14px;
    vertical-align: -2px;
    color: var(--text-3);
    cursor: pointer;
    user-select: none;
    -webkit-user-select: none;
  }
  button.tw:hover {
    color: var(--text);
  }
  .k {
    color: var(--y-key);
  }
  .k.idx {
    color: var(--y-punct);
  }
  .p {
    color: var(--y-punct);
  }
  .s {
    color: var(--y-str);
  }
  .n {
    color: var(--y-num);
  }
  .b {
    color: var(--y-bool);
  }
  .peek,
  .dim {
    color: var(--text-3);
  }
  .pill {
    margin-left: 8px;
    display: inline-block;
    padding: 0 6px;
    border-radius: 8px;
    background: var(--surface-2);
    color: var(--text-2);
    font-family: var(--font-ui);
    font-size: 10.5px;
    line-height: 16px;
    vertical-align: 1px;
    cursor: pointer;
    user-select: none;
    -webkit-user-select: none;
  }
  .pill.first {
    margin-left: 0;
    margin-right: 8px;
  }
  .pill:hover,
  .pill.on {
    background: var(--selected);
    color: var(--accent);
  }
  .acts {
    display: inline-flex;
    gap: 2px;
    margin-left: 8px;
    vertical-align: -2px;
    opacity: 0;
    user-select: none;
    -webkit-user-select: none;
  }
  .jr:hover .acts,
  .acts:focus-within {
    opacity: 1;
  }
  .acts button {
    display: grid;
    place-items: center;
    width: 16px;
    height: 16px;
    border-radius: 3px;
    color: var(--text-3);
    cursor: pointer;
  }
  .acts button:hover {
    background: var(--surface-3);
    color: var(--text);
  }
  .blk {
    margin: 2px 0 4px;
    padding: 6px 8px;
    max-width: 140ch;
    border-left: 2px solid var(--line);
    background: var(--surface);
    color: var(--y-str);
    font: inherit;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
</style>
