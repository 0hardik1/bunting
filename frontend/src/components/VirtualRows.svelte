<script lang="ts" generics="T">
  import { flushSync, untrack, type Snippet } from 'svelte'

  // A list that renders only the rows near the view. The rows can have
  // different heights: a row is measured while it is in the page, and an
  // estimate is used before that. This is for long lists of rows that wrap,
  // such as log lines and events. For rows of one fixed height, VirtualList
  // is simpler.
  //
  // The view does not jump when rows above it change: the row at the top
  // edge stays where it is. With tail set, the view follows the end of the
  // list until the user scrolls up.
  type Key = string | number

  let {
    items,
    key,
    row,
    estimate = 30,
    header,
    headerHeight = 0,
    after,
    empty,
    minWidth = 0,
    overscan = 500,
    natural = false,
    tail = false,
    follow = $bindable(false),
    width = $bindable(0),
    scroller = $bindable(),
    class: cls = '',
  }: {
    items: T[]
    key: (item: T) => Key
    row: Snippet<[T, number]>
    // The height of a row before it is measured. A function must be cheap
    // and must return the same value for the same row.
    estimate?: number | ((item: T) => number)
    // The header stays at the top of the scroller.
    header?: Snippet
    headerHeight?: number
    // Content after the last row.
    after?: Snippet
    empty?: Snippet
    minWidth?: number
    // Rows are rendered this many pixels before and after the view.
    overscan?: number
    // Rows keep their natural width and the list scrolls sideways.
    natural?: boolean
    // The list is a log: new rows come at its end, old rows go away at its
    // start, and the view can follow the end.
    tail?: boolean
    follow?: boolean
    width?: number
    scroller?: HTMLDivElement
    class?: string
  } = $props()

  const heights = new Map<Key, number>()
  let rev = $state(0)
  let scrollTop = $state(0)
  let viewH = $state(600)

  // offsets[i] is the top of row i. offsets[n] is the height of all rows.
  //
  // A change of the rows computes all offsets again. Two usual changes
  // cost much less:
  //  - Only some heights changed (new rows were measured): the rows after
  //    them move.
  //  - With tail set, rows went away at the start and new rows came at the
  //    end: the offsets of the rows that stay are used again.
  let lastItems: T[] | null = null
  let lastEstimate: unknown = null
  let lastOff: Float64Array = new Float64Array(1)
  // Measured heights that are not in lastOff yet: the row index and the height.
  let patches: { i: number; h: number }[] = []
  let rebuild = false
  // In natural mode: the largest width of the rows that were in the page.
  // The list keeps this width, so the horizontal scroll bar does not jump
  // when a long row goes out of view.
  let wide = $state(0)

  let offsets = $derived.by(() => {
    rev
    const list = items
    const e = estimate
    const n = list.length
    const keyOf = key
    const fixed = typeof e === 'function' ? 0 : e
    const fn = typeof e === 'function' ? e : null
    const old = lastItems
    let off: Float64Array | null = null
    if (old && e === lastEstimate && !rebuild) {
      if (list === old) {
        if (patches.length) {
          off = lastOff.slice()
          patches.sort((a, b) => a.i - b.i)
          let shift = 0
          let p = 0
          for (let i = patches[0].i; i <= n; i++) {
            off[i] += shift
            while (p < patches.length && patches[p].i === i) {
              shift += patches[p].h - (lastOff[i + 1] - lastOff[i])
              p++
            }
          }
        }
      } else if (tail && !patches.length && n && old.length) {
        // The rows from old[drop] to the end of old are the first rows of
        // the new list.
        const drop = old.indexOf(list[0])
        const kept = old.length - drop
        if (drop >= 0 && kept <= n && list[kept - 1] === old[old.length - 1]) {
          off = new Float64Array(n + 1)
          const base = lastOff[drop]
          for (let i = 0; i <= kept; i++) off[i] = lastOff[drop + i] - base
          let y = off[kept]
          for (let i = kept; i < n; i++) {
            off[i] = y
            const it = list[i]
            y += heights.get(keyOf(it)) ?? (fn ? fn(it) : fixed)
          }
          off[n] = y
        }
      }
    }
    if (!off) {
      off = new Float64Array(n + 1)
      let y = 0
      for (let i = 0; i < n; i++) {
        off[i] = y
        const it = list[i]
        y += heights.get(keyOf(it)) ?? (fn ? fn(it) : fixed)
      }
      off[n] = y
    }
    patches = []
    rebuild = false
    lastItems = list
    lastEstimate = e
    lastOff = off
    return off
  })

  // The last row whose top is at or above y.
  function indexAt(off: Float64Array, y: number): number {
    let lo = 0
    let hi = off.length - 2
    if (hi < 0) return 0
    while (lo < hi) {
      const mid = (lo + hi + 1) >> 1
      if (off[mid] <= y) lo = mid
      else hi = mid - 1
    }
    return lo
  }

  let start = $derived(indexAt(offsets, scrollTop - headerHeight - overscan))
  let end = $derived(Math.min(items.length, indexAt(offsets, scrollTop - headerHeight + viewH + overscan) + 1))
  let visible = $derived(items.slice(start, end))

  const ro = new ResizeObserver((entries) => {
    let changed = false
    for (const e of entries) {
      const el = e.target as HTMLElement & { __k?: Key }
      if (el.__k === undefined || !el.isConnected) continue
      const h = e.borderBoxSize?.[0]?.blockSize ?? el.getBoundingClientRect().height
      if (h === 0 && el.offsetParent === null) continue
      if (natural) {
        const w = e.borderBoxSize?.[0]?.inlineSize ?? 0
        if (w > wide + 0.5) wide = w
      }
      const prev = heights.get(el.__k)
      if (prev === undefined || Math.abs(prev - h) > 0.25) {
        heights.set(el.__k, h)
        const i = Number(el.dataset.i)
        if (i < items.length && key(items[i]) === el.__k) patches.push({ i, h })
        else rebuild = true
        changed = true
      }
    }
    if (changed) {
      rev++
      // Correct the scroll position before the browser paints. Without
      // this, the rows in view move for one frame when a row above them
      // gets its measured height. If this puts new rows in the page, the
      // browser reports "ResizeObserver loop completed with undelivered
      // notifications": it measures the new rows in the next frame, and
      // nothing is lost.
      flushSync()
    }
  })

  function measure(node: HTMLElement, k: Key) {
    const el = node as HTMLElement & { __k?: Key }
    el.__k = k
    ro.observe(node)
    return {
      update(next: Key) {
        el.__k = next
      },
      destroy() {
        ro.unobserve(node)
      },
    }
  }

  // The anchor: the row at the top edge of the view, and how far the view
  // is into this row.
  let anchorKey: Key | null = null
  let anchorIdx = 0
  let anchorInto = 0
  // The last position that this component set while it followed the end.
  let pinnedTop = 0
  let lastTop = 0

  function setAnchor(el: HTMLDivElement) {
    const n = items.length
    if (!n) {
      anchorKey = null
      return
    }
    const off = offsets
    const y = el.scrollTop - headerHeight
    anchorIdx = indexAt(off, y)
    anchorKey = key(items[anchorIdx])
    anchorInto = y - off[anchorIdx]
  }

  function findAnchor(): number {
    const n = items.length
    if (!n || anchorKey === null) return -1
    const i = Math.min(anchorIdx, n - 1)
    if (key(items[i]) === anchorKey) return i
    // Look near the old position first.
    for (let d = 1; d < n; d++) {
      const a = i - d
      const b = i + d
      if (a < 0 && b >= n) break
      if (a >= 0 && key(items[a]) === anchorKey) return a
      if (b < n && key(items[b]) === anchorKey) return b
    }
    return -1
  }

  // After each change of the rows or of their heights: follow the end, or
  // keep the anchor row where it was.
  $effect(() => {
    const off = offsets
    follow
    untrack(() => {
      const el = scroller
      if (!el) return
      if (tail && follow) {
        const max = el.scrollHeight - el.clientHeight
        if (Math.abs(el.scrollTop - max) > 0.5) el.scrollTop = max
        pinnedTop = lastTop = scrollTop = el.scrollTop
      } else if (tail || el.scrollTop > 0.5) {
        // At the very top of a list that grows at its start, new rows are
        // allowed to move the content down.
        const i = findAnchor()
        if (i >= 0) {
          const want = headerHeight + off[i] + anchorInto
          if (Math.abs(want - el.scrollTop) > 0.5) {
            el.scrollTop = want
            lastTop = scrollTop = el.scrollTop
          }
        }
      }
      setAnchor(el)
      if (heights.size > items.length * 2 + 2000) {
        const keep = new Set(items.map(key))
        for (const k of heights.keys()) if (!keep.has(k)) heights.delete(k)
      }
    })
  })

  function onScroll() {
    const el = scroller!
    const st = el.scrollTop
    scrollTop = st
    if (tail) {
      const fromEnd = el.scrollHeight - st - el.clientHeight
      if (follow && st < pinnedTop - 1 && fromEnd > 24) follow = false
      else if (!follow && st > lastTop && fromEnd < 4) follow = true
    }
    lastTop = st
    setAnchor(el)
  }

  // A scroll up with the wheel or the trackpad stops the follow mode at
  // once. The listener is passive, so it does not slow the scrolling down.
  $effect(() => {
    const el = scroller
    if (!el || !tail) return
    const onWheel = (e: WheelEvent) => {
      if (e.deltaY < 0 && follow && el.scrollHeight > el.clientHeight + 1) follow = false
    }
    el.addEventListener('wheel', onWheel, { passive: true })
    return () => el.removeEventListener('wheel', onWheel)
  })

  $effect(() => () => ro.disconnect())

  // Call this when something changed the height of all rows, for example the
  // wrap mode. The measured heights of the rows that are not in the page
  // are of no use after that.
  export function reset() {
    const keep = new Set(visible.map(key))
    for (const k of heights.keys()) if (!keep.has(k)) heights.delete(k)
    wide = 0
    rebuild = true
    rev++
  }

  export function scrollToEnd() {
    if (scroller) scroller.scrollTop = scroller.scrollHeight
  }

  export function scrollToTop() {
    if (scroller) scroller.scrollTop = 0
  }
</script>

<div class="vr {cls}" bind:this={scroller} bind:clientHeight={viewH} bind:clientWidth={width} onscroll={onScroll}>
  <div class="inner" style:min-width={minWidth ? `${minWidth}px` : undefined}>
    {#if header}{@render header()}{/if}
    {#if items.length === 0}
      {#if empty}{@render empty()}{/if}
    {:else}
      <div class="space" style:height="{offsets[items.length]}px" style:min-width={natural && wide ? `${wide}px` : undefined}>
        <div class="win" class:natural style:transform="translateY({offsets[start]}px)">
          {#each visible as item, i (key(item))}
            <div class="vrow" data-i={start + i} use:measure={key(item)}>{@render row(item, start + i)}</div>
          {/each}
        </div>
      </div>
    {/if}
    {#if after}{@render after()}{/if}
  </div>
</div>

<style>
  .vr {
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
  .win.natural {
    right: auto;
    width: max-content;
    min-width: 100%;
  }
  .vrow {
    display: flow-root;
  }
</style>
