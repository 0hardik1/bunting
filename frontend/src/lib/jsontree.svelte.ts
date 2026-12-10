import { SvelteMap } from 'svelte/reactivity'

// The state of one JSON tree: which nodes are open and how much of each
// node is in view. The log view keeps it for each open line, because the
// list removes the tree from the page when the line scrolls out of view.
export class TreeState {
  private open = new SvelteMap<string, boolean>()
  private shown = new SvelteMap<string, number>()
  private flags = new SvelteMap<string, boolean>()
  // Set by "Expand all" and "Collapse all". It applies to each node that
  // the user did not open or close after that.
  private all = $state<boolean | null>(null)
  // "Expand all" opens the nodes above this depth only.
  private allDepth = Infinity

  // auto is the state of a node that nothing has changed.
  isOpen(path: string, depth: number, auto: boolean): boolean {
    const own = this.open.get(path)
    if (own !== undefined) return own
    if (this.all === true) return depth < this.allDepth || auto
    if (this.all === false) return false
    return auto
  }

  setOpen(path: string, open: boolean) {
    this.open.set(path, open)
  }

  setAll(open: boolean, depth = Infinity) {
    this.open.clear()
    this.allDepth = depth
    this.all = open
  }

  // The number of children of a node that are in view.
  count(path: string, initial: number): number {
    return this.shown.get(path) ?? initial
  }

  setCount(path: string, n: number) {
    this.shown.set(path, n)
  }

  // Other switches of a node, for example "show all of a long text".
  flag(key: string): boolean {
    return this.flags.get(key) ?? false
  }

  setFlag(key: string, on: boolean) {
    this.flags.set(key, on)
  }
}

// The separator of the parts of a path. Keys do not have this character.
export const PATH_SEP = '\u0001'

export type JsonKind = 'object' | 'array' | 'string' | 'number' | 'boolean' | 'null'

export function kindOf(v: unknown): JsonKind {
  if (v === null || v === undefined) return 'null'
  if (Array.isArray(v)) return 'array'
  const t = typeof v
  if (t === 'object') return 'object'
  if (t === 'string') return 'string'
  if (t === 'boolean') return 'boolean'
  return 'number'
}

// The text to put in the log filter to find lines with this value. A log
// line has a string in its JSON form, so the text has the same escapes.
export function filterTextOf(v: unknown, max = 200): string {
  const s = typeof v === 'string' ? JSON.stringify(v.length > max ? v.slice(0, max) : v).slice(1, -1) : String(v)
  // A text between two slashes is a regular expression for the filter.
  return s.length > 2 && s.startsWith('/') && s.endsWith('/') ? s.slice(0, -1) : s
}

// True if a string looks like a JSON document.
export function looksLikeJson(s: string): boolean {
  if (s.length < 2) return false
  const a = s.charCodeAt(0)
  const b = s.charCodeAt(s.length - 1)
  return (a === 123 && b === 125) || (a === 91 && b === 93)
}

// A value in a few characters, for the summary of a closed node.
export function brief(v: unknown, max = 24): string {
  if (typeof v === 'string') return JSON.stringify(v.length > max ? v.slice(0, max) + '…' : v)
  if (v === null || v === undefined) return 'null'
  if (Array.isArray(v)) return v.length ? `[${v.length}]` : '[]'
  if (typeof v === 'object') {
    for (const _ in v) return '{…}'
    return '{}'
  }
  return String(v)
}

// The number of rows that a tree with all nodes open has. A node shows at
// most cap children. The count stops at limit.
export function countRows(v: unknown, limit: number, cap: number): number {
  let n = 0
  const walk = (x: unknown) => {
    if (++n >= limit || x === null || typeof x !== 'object') return
    let i = 0
    if (Array.isArray(x)) {
      for (const y of x) {
        if (i++ >= cap || n >= limit) return
        walk(y)
      }
    } else {
      for (const k in x) {
        if (i++ >= cap || n >= limit) return
        walk((x as Record<string, unknown>)[k])
      }
    }
  }
  walk(v)
  return n
}

// The children of a node that are in view at first.
export const FIRST_CHILDREN = 100
