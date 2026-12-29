<script lang="ts">
  import { onDestroy, tick, untrack } from 'svelte'
  import Icon from '../Icon.svelte'
  import { insights } from '../../lib/insights.svelte'
  import { acquire, release } from '../../lib/livetable.svelte'
  import { app } from '../../lib/state.svelte'

  // The namespaces whose app logs Bunting reads, as chips, and a list to
  // select them. The parent makes a new component for another cluster.
  let { ctx: ctxProp, primary = false }: { ctx: string; primary?: boolean } = $props()
  const ctx = untrack(() => ctxProp)

  // The settings can also show a cluster that is not connected. The user
  // then writes the name.
  const table = untrack(() => (app.clusters[ctx] ? acquire({ context: ctx, key: 'namespaces' }) : null))
  onDestroy(() => table && release(table))

  let watched = $derived(insights.watched(ctx))
  let open = $state(false)
  let q = $state('')
  let sel = $state(0)
  let input: HTMLInputElement | undefined = $state()
  let button: HTMLButtonElement | undefined = $state()
  let listEl: HTMLDivElement | undefined = $state()

  let names = $derived([...new Set([...(table?.rows.map((r) => r.name) ?? []), ...watched])].sort())
  let query = $derived(q.trim().toLowerCase())
  let options = $derived.by(() => {
    const hits = names.filter((n) => n.includes(query))
    // A user with few rights can read a namespace, but not the list of all.
    const free = query && !names.includes(query) && /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/.test(query) && (!table || table.status === 'error')
    return free ? [...hits, query] : hits
  })

  async function toggle() {
    open = !open
    q = ''
    sel = 0
    if (!open) return
    await tick()
    input?.focus()
  }

  async function onKey(e: KeyboardEvent) {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault()
      if (!options.length) return
      sel = (sel + (e.key === 'ArrowDown' ? 1 : -1) + options.length) % options.length
      await tick()
      listEl?.querySelector('.opt.sel')?.scrollIntoView({ block: 'nearest' })
    } else if (e.key === 'Enter') {
      e.preventDefault()
      const n = options[Math.min(sel, options.length - 1)]
      if (n) insights.toggleWatch(ctx, n)
    }
  }

  function pick(n: string) {
    insights.toggleWatch(ctx, n)
    // The keys work in the text field.
    input?.focus()
  }

  // Escape closes only this list, wherever the focus is. The chat and the
  // settings use the same key, so this one comes first.
  function onEscape(e: KeyboardEvent) {
    if (!open || e.key !== 'Escape' || e.isComposing) return
    e.preventDefault()
    e.stopPropagation()
    open = false
    button?.focus()
  }

  let refused = $derived(table?.status === 'error')
  let note = $derived.by(() => {
    if (!table) return 'The cluster is not connected, so write the name.'
    if (refused) return 'Bunting cannot list the namespaces, so write the name.'
    if (query) return 'No namespace has this name.'
    return table.status === 'loading' ? 'Loading' : 'There is no namespace.'
  })
</script>

<svelte:window onkeydowncapture={onEscape} />

<div class="watch">
  {#each watched as n (n)}
    <span class="chip"
      >{n}<button aria-label="Do not watch {n}" title="Do not watch this namespace" onclick={() => insights.toggleWatch(ctx, n)}><Icon name="x" size={11} stroke={2} /></button></span>
  {/each}
  <div class="add">
    <button class="btn" class:primary bind:this={button} aria-expanded={open} onclick={toggle}><Icon name="plus" size={13} />{watched.length ? 'Namespace' : 'Select namespaces'}</button>
    {#if open}
      <div class="scrim" role="presentation" onclick={() => (open = false)}></div>
      <div class="pop">
        <label class="field">
          <Icon name="search" size={13} />
          <input bind:this={input} bind:value={q} oninput={() => (sel = 0)} onkeydown={onKey} placeholder={table && !refused ? 'Filter namespaces' : 'Write a name'} spellcheck="false" autocomplete="off" />
        </label>
        <div class="list" bind:this={listEl}>
          {#each options as n, i (n)}
            {@const on = watched.includes(n)}
            <button class="opt" class:sel={i === sel} aria-pressed={on} onmousemove={() => (sel = i)} onclick={() => pick(n)}>
              <span class="n">{n}</span>{#if on}<Icon name="check" size={13} />{/if}
            </button>
          {:else}
            <div class="note">{note}</div>
          {/each}
        </div>
      </div>
    {/if}
  </div>
</div>

<style>
  .watch {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
  }
  .chip {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 24px;
    max-width: 260px;
    padding: 0 5px 0 9px;
    border-radius: 6px;
    background: var(--surface-2);
    border: 1px solid var(--line-soft);
    font-size: var(--fs-sm);
  }
  .chip button {
    display: grid;
    place-items: center;
    width: 16px;
    height: 16px;
    border-radius: 4px;
    color: var(--text-3);
  }
  .chip button:hover {
    background: var(--hover-2);
    color: var(--text);
  }
  .add {
    position: relative;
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
    max-height: 320px;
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
    gap: 8px;
    width: 100%;
    height: 28px;
    padding: 0 8px;
    border-radius: 6px;
    text-align: left;
  }
  .opt.sel {
    background: var(--hover-2);
  }
  .n {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .opt :global(.icon) {
    flex: none;
    color: var(--accent);
  }
  .note {
    padding: 8px;
    color: var(--text-3);
    font-size: var(--fs-sm);
  }
</style>
