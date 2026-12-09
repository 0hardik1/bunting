<script lang="ts">
  import Tree from './Tree.svelte'

  // A readable tree of any JSON value, for kinds without a special view.
  let { value, depth = 0 }: { value: any; depth?: number } = $props()

  let open = $state<Record<string, boolean>>({})

  function isObj(v: any) {
    return v !== null && typeof v === 'object'
  }
  function scalarText(v: any): string {
    if (v === null) return 'null'
    if (typeof v === 'string') return v
    return String(v)
  }
  function summary(v: any): string {
    if (Array.isArray(v)) return `${v.length} ${v.length === 1 ? 'item' : 'items'}`
    const n = Object.keys(v).length
    return `${n} ${n === 1 ? 'field' : 'fields'}`
  }
  function primitiveArray(v: any): boolean {
    return Array.isArray(v) && v.every((x) => !isObj(x))
  }
</script>

{#if Array.isArray(value) && primitiveArray(value)}
  <span class="labels">{#each value as x, i (i)}<span class="lchip">{scalarText(x)}</span>{/each}</span>
{:else if isObj(value)}
  <div class="tree" class:nested={depth > 0}>
    {#each Array.isArray(value) ? value.map((v: any, i: number) => [String(i), v]) : Object.entries(value) as [k, v] (k)}
      <div class="node">
        {#if isObj(v) && !primitiveArray(v)}
          {@const isOpen = open[k] ?? depth < 2}
          <button class="key toggle" onclick={() => (open[k] = !isOpen)}>
            <span class="tri" class:closed={!isOpen}>▾</span>{Array.isArray(value) ? `#${+k + 1}` : k}
            {#if !isOpen}<span class="sum">{summary(v)}</span>{/if}
          </button>
          {#if isOpen}<Tree value={v} depth={depth + 1} />{/if}
        {:else}
          <span class="key">{Array.isArray(value) ? `#${+k + 1}` : k}</span>
          {#if isObj(v)}<Tree value={v} depth={depth + 1} />{:else}<span class="val mono selectable" class:str={typeof v === 'string'}>{scalarText(v)}</span>{/if}
        {/if}
      </div>
    {/each}
  </div>
{:else}
  <span class="val mono selectable">{scalarText(value)}</span>
{/if}

<style>
  .tree {
    display: flex;
    flex-direction: column;
    gap: 3px;
  }
  .tree.nested {
    margin: 2px 0 4px 6px;
    padding-left: 12px;
    border-left: 1px solid var(--line-soft);
  }
  .node {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 2px 10px;
  }
  .node > :global(.tree) {
    flex-basis: 100%;
  }
  .key {
    color: var(--text-2);
    min-width: 140px;
    text-align: left;
  }
  .toggle {
    display: inline-flex;
    gap: 6px;
    align-items: baseline;
    color: var(--text);
    font-weight: 500;
  }
  .tri {
    display: inline-block;
    color: var(--text-3);
    transition: transform 120ms;
    font-size: 10px;
  }
  .tri.closed {
    transform: rotate(-90deg);
  }
  .sum {
    color: var(--text-3);
    font-weight: 400;
    font-size: var(--fs-sm);
  }
  .val {
    overflow-wrap: anywhere;
    font-size: 12px;
  }
</style>
