<script lang="ts">
  import { onDestroy, tick } from 'svelte'
  import Icon from './Icon.svelte'
  import { acquire, release } from '../lib/livetable.svelte'
  import { app } from '../lib/state.svelte'

  let { ctx }: { ctx: string } = $props()

  const table = acquire({ context: ctx, key: 'namespaces' })
  onDestroy(() => release(table))

  let open = $state(false)
  let q = $state('')
  let sel = $state(0)
  let input: HTMLInputElement | undefined = $state()
  let listEl: HTMLDivElement | undefined = $state()

  let value = $derived(app.namespace(ctx))
  let names = $derived(table.rows.map((r) => r.name).sort())
  let options = $derived(['', ...names.filter((n) => n.toLowerCase().includes(q.toLowerCase().trim()))])

  async function toggle() {
    open = !open
    q = ''
    sel = Math.max(0, options.indexOf(value))
    if (open) {
      await tick()
      input?.focus()
      listEl?.querySelector('.opt.sel')?.scrollIntoView({ block: 'nearest' })
    }
  }

  function pick(ns: string) {
    app.setNamespace(ctx, ns)
    open = false
  }

  async function onKey(e: KeyboardEvent) {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault()
      sel = (sel + (e.key === 'ArrowDown' ? 1 : -1) + options.length) % options.length
      await tick()
      listEl?.querySelector('.opt.sel')?.scrollIntoView({ block: 'nearest' })
    } else if (e.key === 'Enter') {
      e.preventDefault()
      pick(options[sel] ?? '')
    } else if (e.key === 'Escape') {
      e.preventDefault()
      e.stopPropagation()
      open = false
    }
  }

  $effect(() => {
    q
    sel = q ? 1 : 0
  })
</script>

<div class="np">
  <button class="trigger no-drag" class:set={!!value} onclick={toggle} title="Namespace">
    <Icon name="folder" size={14} />
    <span class="v">{value || 'All namespaces'}</span>
    {#if value}
      <span
        class="clear"
        role="button"
        tabindex="-1"
        title="Show all namespaces"
        onclick={(e) => {
          e.stopPropagation()
          pick('')
        }}
        onkeydown={() => {}}><Icon name="x" size={12} /></span>
    {:else}
      <Icon name="chevron-down" size={13} />
    {/if}
  </button>
  {#if open}
    <div class="scrim" role="presentation" onclick={() => (open = false)}></div>
    <div class="pop no-drag">
      <label class="field">
        <Icon name="search" size={13} />
        <input bind:this={input} bind:value={q} onkeydown={onKey} placeholder="Filter namespaces" spellcheck="false" />
      </label>
      <div class="list" bind:this={listEl}>
        {#each options as ns, i (ns)}
          <button class="opt" class:sel={i === sel} class:cur={ns === value} onmousemove={() => (sel = i)} onclick={() => pick(ns)}>
            {#if ns === ''}<span class="all">All namespaces</span>{:else}{ns}{/if}
            {#if ns === value}<Icon name="check" size={13} />{/if}
          </button>
        {/each}
        {#if table.status === 'error'}
          <div class="note">{table.error}</div>
        {/if}
      </div>
    </div>
  {/if}
</div>

<style>
  .np {
    position: relative;
  }
  .trigger {
    display: flex;
    align-items: center;
    gap: 7px;
    height: 28px;
    max-width: 230px;
    padding: 0 9px;
    border-radius: var(--r-md);
    border: 1px solid var(--line);
    background: var(--surface);
    color: var(--text-2);
  }
  .trigger:hover {
    background: var(--surface-2);
  }
  .trigger.set {
    color: var(--text);
    border-color: color-mix(in srgb, var(--accent) 45%, var(--line));
  }
  .v {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .clear {
    display: grid;
    place-items: center;
    width: 16px;
    height: 16px;
    border-radius: 4px;
    color: var(--text-3);
  }
  .clear:hover {
    background: var(--hover-2);
    color: var(--text);
  }
  .scrim {
    position: fixed;
    inset: 0;
    z-index: 30;
  }
  .pop {
    position: absolute;
    top: 34px;
    left: 0;
    width: 260px;
    max-height: 380px;
    display: flex;
    flex-direction: column;
    background: var(--surface);
    border-radius: 10px;
    box-shadow: var(--shadow-pop);
    z-index: 31;
    overflow: hidden;
  }
  .field {
    margin: 7px;
    background: var(--bg);
  }
  .list {
    overflow-y: auto;
    padding: 0 5px 5px;
  }
  .opt {
    display: flex;
    align-items: center;
    justify-content: space-between;
    width: 100%;
    height: 28px;
    padding: 0 8px;
    border-radius: 6px;
    text-align: left;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .opt.sel {
    background: var(--hover-2);
  }
  .opt.cur {
    color: var(--accent);
  }
  .all {
    color: var(--text-2);
  }
  .note {
    padding: 8px;
    color: var(--err);
    font-size: var(--fs-sm);
  }
</style>
