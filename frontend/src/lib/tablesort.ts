// Filter and sort for long live tables.
//
// A table of 20,000 rows changes many times each second, but each change
// touches only a few rows. The functions here do the work for a row one
// time and keep the result while the row object stays the same. (A change
// of an object makes a new row object, see LiveTable.)

// The sort value of one cell: a number when the text starts with one, and
// the text. A value can have a second text, t. It gives the order of the
// rows that have the same first text.
export interface SortValue {
  n: number
  s: string
  t?: string
}

export function sortValue(text: string): SortValue {
  const c = text.charCodeAt(0)
  const numeric = (c >= 48 && c <= 57) || c === 46
  return { n: numeric ? parseFloat(text) : NaN, s: text }
}

// The sort value of a name. A name is text, also when it starts with a
// digit: "2048-game" and "2048-web" are not the same number. The collator
// puts the numbers in a name in the order of their values. then is the
// second text: the name of an object, when the first text is its namespace.
export function nameValue(name: string, then?: string): SortValue {
  return { n: NaN, s: name, t: then }
}

const collator = new Intl.Collator(undefined, { numeric: true })

// The order of two texts. The collator says that some different texts are
// equal: "team-01" and "team-1", because it reads the digits as a number.
// In some locales it also ignores punctuation. Such texts get the order of
// their characters, so that only identical texts are equal. If not, the
// objects of two namespaces would mix in the sort by namespace and name.
function compareText(a: string, b: string): number {
  if (a === b) return 0
  return collator.compare(a, b) || (a < b ? -1 : 1)
}

export function compareValues(a: SortValue, b: SortValue): number {
  if (!isNaN(a.n) && !isNaN(b.n)) return a.n - b.n
  return compareText(a.s, b.s) || (a.t === undefined || b.t === undefined ? 0 : compareText(a.t, b.t))
}

interface Entry<R> {
  r: R
  v: SortValue
  // The number of the last sort call that had this row in its input.
  mark: number
}

// RowSorter sorts the rows of a table. When the input is the last input
// with a few rows changed, it does not sort all rows again: it keeps the
// order of the rows that did not change and puts the changed rows in their
// places. The result is the same as a sort of all rows.
//
// Rows with equal values are in the order that orderOf gives. This must be
// the order of the rows in the input.
export class RowSorter<R extends object> {
  private spec = ''
  private entries = new WeakMap<R, Entry<R>>()
  private lastIn: R[] | null = null
  private out: Entry<R>[] = []
  private outRows: R[] = []
  private gen = 0
  private orderOf: (r: R) => number

  constructor(orderOf: (r: R) => number) {
    this.orderOf = orderOf
  }

  // spec names the sort (column and direction). valueOf returns the sort
  // value of a row and is called one time for each row object.
  sort(rows: R[], spec: string, valueOf: (r: R) => SortValue, desc: boolean): R[] {
    if (spec !== this.spec) {
      this.spec = spec
      this.entries = new WeakMap()
      this.lastIn = null
      this.out = []
    }
    if (rows === this.lastIn) return this.outRows
    const entries = this.entries
    const last = this.gen
    const gen = ++this.gen
    const all: Entry<R>[] = new Array(rows.length)
    const added: Entry<R>[] = []
    for (let i = 0; i < rows.length; i++) {
      const r = rows[i]
      let e = entries.get(r)
      if (!e) {
        e = { r, v: valueOf(r), mark: gen }
        entries.set(r, e)
        added.push(e)
      } else {
        // A known row that was not in the last result is new for the merge.
        if (e.mark !== last) added.push(e)
        e.mark = gen
      }
      all[i] = e
    }
    const dir = desc ? -1 : 1
    const order = this.orderOf
    const cmp = (a: Entry<R>, b: Entry<R>) => dir * compareValues(a.v, b.v) || order(a.r) - order(b.r)

    let out: Entry<R>[]
    if (this.lastIn && added.length * 4 < rows.length) {
      const kept = this.out.filter((e) => e.mark === gen)
      out = added.length ? insertSorted(kept, added.sort(cmp), cmp) : kept
    } else out = all.sort(cmp)
    this.lastIn = rows
    this.out = out
    const res: R[] = new Array(out.length)
    for (let i = 0; i < out.length; i++) res[i] = out[i].r
    return (this.outRows = res)
  }
}

// insertSorted puts the sorted items of add into the sorted list base. It
// finds each place with a binary search, so it compares only a few items,
// however long base is.
function insertSorted<E>(base: E[], add: E[], cmp: (a: E, b: E) => number): E[] {
  const out: E[] = new Array(base.length + add.length)
  let from = 0
  let k = 0
  for (const e of add) {
    // The first place in base[from..] with an item after e.
    let lo = from
    let hi = base.length
    while (lo < hi) {
      const mid = (lo + hi) >> 1
      if (cmp(base[mid], e) <= 0) lo = mid + 1
      else hi = mid
    }
    for (let i = from; i < lo; i++) out[k++] = base[i]
    out[k++] = e
    from = lo
  }
  for (let i = from; i < base.length; i++) out[k++] = base[i]
  return out
}

// A filter over rows. The text of a row is made one time for each row
// object.
export class RowFilter<R extends object> {
  private text = new WeakMap<R, string>()
  private textOf: (r: R) => string

  constructor(textOf: (r: R) => string) {
    this.textOf = textOf
  }

  // The lower-case text of the row: all its searchable parts, one on each
  // line.
  haystack(r: R): string {
    let t = this.text.get(r)
    if (t === undefined) this.text.set(r, (t = this.textOf(r).toLowerCase()))
    return t
  }
}
