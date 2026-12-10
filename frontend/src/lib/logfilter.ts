import type { LogRecord } from './logparse'

// The filter of the log view: a least level, and a text or a regular
// expression.
export interface FilterSpec {
  // The least rank of a level that passes, -1 for all levels.
  min: number
  // The text in lower case, '' for no text. For /regex/ it is the source.
  text: string
  regex: boolean
  re: RegExp | null
}

export const LEVEL_RANK: Record<string, number> = { fatal: 5, error: 4, warn: 3, info: 2, debug: 1, trace: 0, '': 2 }

// text is plain text, or /regex/. Letter case is ignored.
export function compileFilter(text: string, level: 'all' | 'warn' | 'error'): FilterSpec {
  const min = level === 'error' ? 4 : level === 'warn' ? 3 : -1
  const t = text.trim()
  if (!t) return { min, text: '', regex: false, re: null }
  if (t.length > 2 && t.startsWith('/') && t.endsWith('/')) {
    try {
      return { min, text: t, regex: true, re: new RegExp(t.slice(1, -1), 'i') }
    } catch {
      // Not a correct expression: use it as text.
    }
  }
  // A search with an expression makes no copy of the line. A search in a
  // lower-case copy of each line is ten times slower.
  return { min, text: t.toLowerCase(), regex: false, re: new RegExp(t.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), 'i') }
}

export function matches(r: LogRecord, f: FilterSpec): boolean {
  if (r.format === 'note') return f.min < 0 && !f.re
  if (f.min >= 0 && LEVEL_RANK[r.level] < f.min) return false
  return !f.re || f.re.test(r.text)
}

// LogFilter applies a filter to the records of the view. The records are
// in the sequence of their ids, new records come at the end and old records
// go away at the start. Thus, for the same filter, only the new records are
// examined.
export class LogFilter {
  private spec: FilterSpec | null = null
  private out: LogRecord[] = []
  // The id of the last record that was examined.
  private lastId = 0

  apply(records: LogRecord[], spec: FilterSpec): LogRecord[] {
    if (spec.min < 0 && !spec.re) {
      this.spec = null
      return records
    }
    const old = this.spec
    const same = !!old && old.min === spec.min && old.text === spec.text && old.regex === spec.regex
    if (!same) {
      // More text makes the result smaller: look only at the lines that
      // passed before.
      const narrow = !!old && !old.regex && !spec.regex && spec.min >= old.min && !!old.text && spec.text.includes(old.text)
      const from = narrow ? this.out : []
      const rest = narrow ? after(records, this.lastId) : 0
      const out = from.filter((r) => matches(r, spec))
      const kept = from.length ? firstFrom(out, records.length ? records[0].id : Infinity) : 0
      const res = kept ? out.slice(kept) : out
      for (let i = rest; i < records.length; i++) if (matches(records[i], spec)) res.push(records[i])
      this.spec = spec
      this.out = res
      this.lastId = records.length ? records[records.length - 1].id : this.lastId
      return res
    }
    const drop = firstFrom(this.out, records.length ? records[0].id : Infinity)
    const start = after(records, this.lastId)
    let res = this.out
    for (let i = start; i < records.length; i++) {
      const r = records[i]
      if (!matches(r, spec)) continue
      if (res === this.out) res = drop ? this.out.slice(drop) : this.out.slice()
      res.push(r)
    }
    if (res === this.out && drop) res = this.out.slice(drop)
    if (records.length) this.lastId = records[records.length - 1].id
    this.out = res
    return res
  }
}

// The index of the first record with an id of at least id.
function firstFrom(list: LogRecord[], id: number): number {
  let lo = 0
  let hi = list.length
  while (lo < hi) {
    const mid = (lo + hi) >> 1
    if (list[mid].id < id) lo = mid + 1
    else hi = mid
  }
  return lo
}

// The index of the first record with an id after id.
function after(list: LogRecord[], id: number): number {
  return firstFrom(list, id + 1)
}
