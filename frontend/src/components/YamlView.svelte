<script lang="ts">
  import { untrack } from 'svelte'
  import Icon from './Icon.svelte'
  import { copyText } from '../lib/api'
  import { highlightYaml } from '../lib/yaml'

  let {
    yaml,
    name = 'object.yaml',
    secret = false,
    reveal = false,
    onreveal,
  }: { yaml: string; name?: string; secret?: boolean; reveal?: boolean; onreveal?: (v: boolean) => void } = $props()

  // The height of one line, and the space above the first line (see .code).
  const LINE = 20
  const PAD = 10
  // A long YAML (a large CRD or ConfigMap can have 20,000 lines) shows only
  // the lines in view and some lines around them. A YAML with fewer lines
  // than this shows all its lines, so that "select all" and a selection
  // across many screens work as usual.
  const ALL_LINES = 3000
  const AROUND = 40

  let lines = $derived(highlightYaml(yaml))
  let find = $state('')
  let copied = $state(false)
  let findEl: HTMLInputElement | undefined = $state()
  let scroller: HTMLDivElement | undefined = $state()
  let top = $state(0)
  let viewH = $state(600)

  let all = $derived(lines.length <= ALL_LINES)
  let start = $derived(all ? 0 : Math.max(0, Math.floor((top - PAD) / LINE) - AROUND))
  let end = $derived(all ? lines.length : Math.min(lines.length, Math.ceil((top - PAD + viewH) / LINE) + AROUND))
  let shown = $derived(lines.slice(start, end))

  // The longest line, in characters. It gives the width for the horizontal
  // scroll bar, because the widest line is not always in view.
  let widest = $derived.by(() => {
    let m = 0
    for (const l of lines) if (l.text.length > m) m = l.text.length
    return m
  })

  // The line numbers get the width of the largest number.
  let digits = $derived(Math.max(4, String(lines.length).length))

  // The numbers of the lines that contain the text, in order.
  let hits = $derived.by(() => {
    const t = find.trim().toLowerCase()
    const out: number[] = []
    if (!t) return out
    for (let i = 0; i < lines.length; i++) if (lines[i].text.toLowerCase().includes(t)) out.push(i)
    return out
  })
  let matches = $derived(new Set(hits))

  let cur = $state(0)
  let curShown = $derived(Math.min(cur, hits.length - 1))
  $effect(() => {
    find
    // Only a new text goes back to the first match. Without untrack, this
    // effect also ran after each jump, and "next" did not move.
    untrack(() => {
      cur = 0
      jump(0)
    })
  })

  function jump(d: number) {
    if (!hits.length || !scroller) return
    cur = (Math.min(cur, hits.length - 1) + d + hits.length) % hits.length
    // Put the line in the middle of the view.
    scroller.scrollTop = Math.max(0, PAD + hits[cur] * LINE - (scroller.clientHeight - LINE) / 2)
  }

  function copy() {
    copyText(yaml)
    copied = true
    setTimeout(() => (copied = false), 1200)
  }

  function onKey(e: KeyboardEvent) {
    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'f') {
      e.preventDefault()
      findEl?.focus()
      findEl?.select()
    }
  }

  // Indent guides: one per two spaces of indentation.
  function guides(n: number): number[] {
    return Array.from({ length: Math.floor(n / 2) }, (_, i) => i)
  }
</script>

<svelte:window onkeydown={onKey} />

<div class="yv">
  <div class="tools">
    <label class="field find">
      <Icon name="search" size={13} />
      <input
        bind:this={findEl}
        bind:value={find}
        placeholder="Find in YAML"
        spellcheck="false"
        onkeydown={(e) => {
          if (e.key === 'Enter') jump(e.shiftKey ? -1 : 1)
          if (e.key === 'Escape') find = ''
        }} />
      {#if find}<span class="hits num">{hits.length ? `${(curShown + 1).toLocaleString()}/${hits.length.toLocaleString()}` : '0'}</span>{:else}<span class="kbd">⌘F</span>{/if}
    </label>
    {#if secret}
      <button class="btn ghost" class:on={reveal} onclick={() => onreveal?.(!reveal)}>
        <Icon name={reveal ? 'eye-off' : 'eye'} size={14} />{reveal ? 'Hide values' : 'Show values'}
      </button>
    {/if}
    <span class="sp"></span>
    <span class="muted small">Read-only. Bunting does not change objects.</span>
    <button class="btn" onclick={copy}><Icon name={copied ? 'check' : 'copy'} size={14} />{copied ? 'Copied' : 'Copy'}</button>
  </div>
  <div class="code selectable" bind:this={scroller} bind:clientHeight={viewH} onscroll={() => (top = scroller?.scrollTop ?? 0)} aria-label={name}>
    <div class="body" style="height:{lines.length * LINE}px;min-width:calc({widest + digits}ch + 68px);--digits:{digits}">
      <div class="win" style="transform:translateY({start * LINE}px)">
        {#each shown as l, j (start + j)}
          {@const i = start + j}
          <div class="ln" class:hit={matches.has(i)} data-l={i}>
            <span class="no num">{i + 1}</span>
            <span class="tx">{#each guides(l.indent) as g (g)}<span class="guide" style="left:{g * 2}ch"></span>{/each}{@html l.html}</span>
          </div>
        {/each}
      </div>
    </div>
  </div>
</div>

<style>
  .yv {
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
  }
  .tools {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 10px 20px;
    border-bottom: 1px solid var(--line-soft);
  }
  .find {
    width: 240px;
  }
  .hits {
    color: var(--text-3);
    font-size: var(--fs-xs);
  }
  .sp {
    flex: 1;
  }
  .small {
    font-size: var(--fs-sm);
  }
  .code {
    flex: 1;
    overflow: auto;
    padding: 10px 0 40px;
    font-family: var(--font-mono);
    font-size: 12.5px;
    /* The same as LINE in the script. */
    line-height: 20px;
    tab-size: 2;
  }
  .ln {
    display: flex;
    min-width: max-content;
    height: 20px;
  }
  .ln.hit {
    background: var(--warn-bg);
  }
  .no {
    flex: none;
    box-sizing: border-box;
    width: calc(var(--digits, 4) * 1ch + 26px);
    padding-right: 18px;
    text-align: right;
    color: var(--text-3);
    opacity: 0.7;
    user-select: none;
    -webkit-user-select: none;
  }
  .tx {
    position: relative;
    white-space: pre;
    color: var(--text);
    padding-right: 24px;
  }
  .guide {
    position: absolute;
    top: 0;
    bottom: 0;
    width: 1px;
    background: var(--line-soft);
  }
  .tx :global(.y-key) {
    color: var(--y-key);
  }
  .tx :global(.y-str) {
    color: var(--y-str);
  }
  .tx :global(.y-qstr) {
    color: var(--y-qstr);
  }
  .tx :global(.y-num) {
    color: var(--y-num);
  }
  .tx :global(.y-bool) {
    color: var(--y-bool);
  }
  .tx :global(.y-punct) {
    color: var(--y-punct);
  }
  .tx :global(.y-comment) {
    color: var(--y-comment);
    font-style: italic;
  }
  .tx :global(.y-block) {
    color: var(--y-str);
  }
</style>
