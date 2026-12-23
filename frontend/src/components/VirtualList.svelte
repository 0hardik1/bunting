<script lang="ts" generics="T">
  import { untrack, type Snippet } from 'svelte'
  import { viewShift } from '../lib/viewshift'

  // Renders only the rows in view, so lists with thousands of objects stay
  // fast. The header stays at the top of the same scroller, so horizontal
  // scrolling moves header and rows together.
  //
  // The rows in view stay where they are when rows above them come or go.
  let {
    items,
    key,
    rowHeight = 30,
    headerHeight = 0,
    minWidth = 0,
    view = '',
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
    // Names the sort and the filter of the items. When it changes, the user
    // asked for a different list. The scroll position then stays, and the
    // rows move.
    view?: string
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

  // Before the page gets the new rows: find how far the rows in view move,
  // and render the rows of the new position. Read the position from the
  // element here, because the browser can change it when the list gets
  // shorter, and the last scroll event can be one frame old.
  let lastItems: T[] = []
  let lastView = ''
  let want: number | null = null
  $effect.pre(() => {
    const next = items
    const v = view
    untrack(() => {
      const old = lastItems
      const same = v === lastView
      lastItems = next
      lastView = v
      // At the top of the list, new rows are allowed to move the content
      // down, so that the user sees them.
      if (!scroller || !same || next === old || scroller.scrollTop < 1) return
      const top = scroller.scrollTop
      const first = Math.floor(top / rowHeight)
      const last = Math.ceil((top + height - headerHeight) / rowHeight)
      const shift = viewShift(old, next, first, last, key)
      if (shift) scrollTop = want = Math.max(0, top + shift * rowHeight)
    })
  })

  // After the page has the new rows, and before the browser paints.
  $effect(() => {
    items
    untrack(() => {
      if (want === null || !scroller) return
      scroller.scrollTop = want
      want = null
      // The browser keeps the position in the limits of the list.
      scrollTop = scroller.scrollTop
    })
  })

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
    /* This component keeps the scroll position itself. */
    overflow-anchor: none;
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
