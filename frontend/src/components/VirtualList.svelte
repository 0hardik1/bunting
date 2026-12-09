<script lang="ts" generics="T">
  import type { Snippet } from 'svelte'

  // Renders only the rows in view, so lists with thousands of objects stay
  // fast. The header stays at the top of the same scroller, so horizontal
  // scrolling moves header and rows together.
  let {
    items,
    key,
    rowHeight = 30,
    headerHeight = 0,
    minWidth = 0,
    header,
    row,
    empty,
    scroller = $bindable(),
  }: {
    items: T[]
    key: (item: T) => string
    rowHeight?: number
    headerHeight?: number
    minWidth?: number
    header?: Snippet
    row: Snippet<[T, number]>
    empty?: Snippet
    scroller?: HTMLDivElement
  } = $props()

  let scrollTop = $state(0)
  let height = $state(800)
  const overscan = 12

  let start = $derived(Math.max(0, Math.floor((scrollTop - headerHeight) / rowHeight) - overscan))
  let end = $derived(Math.min(items.length, Math.ceil((scrollTop + height) / rowHeight) + overscan))
  let visible = $derived(items.slice(start, end))

  export function scrollToIndex(i: number) {
    if (!scroller) return
    const top = headerHeight + i * rowHeight
    const bottom = top + rowHeight
    if (top - headerHeight < scroller.scrollTop) scroller.scrollTop = top - headerHeight
    else if (bottom > scroller.scrollTop + height) scroller.scrollTop = bottom - height
  }
</script>

<div class="vl" bind:this={scroller} bind:clientHeight={height} onscroll={() => (scrollTop = scroller!.scrollTop)}>
  <div class="inner" style="min-width:{minWidth}px">
    {#if header}{@render header()}{/if}
    {#if items.length === 0 && empty}
      {@render empty()}
    {:else}
      <div class="space" style="height:{items.length * rowHeight}px">
        <div class="win" style="transform:translateY({start * rowHeight}px)">
          {#each visible as item, i (key(item))}
            {@render row(item, start + i)}
          {/each}
        </div>
      </div>
    {/if}
  </div>
</div>

<style>
  .vl {
    flex: 1;
    min-height: 0;
    overflow: auto;
    position: relative;
  }
  .inner {
    min-height: 100%;
  }
  .space {
    position: relative;
  }
  .win {
    position: absolute;
    left: 0;
    right: 0;
    top: 0;
    will-change: transform;
  }
</style>
