<script lang="ts">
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

  let lines = $derived(highlightYaml(yaml))
  let find = $state('')
  let copied = $state(false)
  let findEl: HTMLInputElement | undefined = $state()
  let scroller: HTMLDivElement | undefined = $state()

  let matches = $derived.by(() => {
    const t = find.trim().toLowerCase()
    if (!t) return new Set<number>()
    const s = new Set<number>()
    lines.forEach((l, i) => {
      if (l.text.toLowerCase().includes(t)) s.add(i)
    })
    return s
  })

  let cur = $state(0)
  $effect(() => {
    find
    cur = 0
    jump(0)
  })

  function jump(d: number) {
    const arr = [...matches]
    if (!arr.length || !scroller) return
    cur = (cur + d + arr.length) % arr.length
    const el = scroller.querySelector(`[data-l="${arr[cur]}"]`)
    el?.scrollIntoView({ block: 'center' })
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
      {#if find}<span class="hits num">{matches.size ? `${cur + 1}/${matches.size}` : '0'}</span>{:else}<span class="kbd">⌘F</span>{/if}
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
  <div class="code selectable" bind:this={scroller} aria-label={name}>
    {#each lines as l, i (i)}
      <div class="ln" class:hit={matches.has(i)} data-l={i}>
        <span class="no num">{i + 1}</span>
        <span class="tx">{#each guides(l.indent) as g (g)}<span class="guide" style="left:{g * 2}ch"></span>{/each}{@html l.html}</span>
      </div>
    {/each}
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
    line-height: 1.62;
    tab-size: 2;
  }
  .ln {
    display: flex;
    min-width: max-content;
  }
  .ln.hit {
    background: var(--warn-bg);
  }
  .no {
    flex: none;
    width: 56px;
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
