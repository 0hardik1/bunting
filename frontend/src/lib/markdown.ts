// A small Markdown parser for the answers of the AI.
//
// The AI reads data that other people control: logs, names, events. Its
// answer is thus not safe. The parser makes a tree of plain values, and
// Markdown.svelte makes the elements from it. No HTML passes through: a tag
// in the answer is text. Links and images are also only text, because a
// request to an address in the answer could carry cluster data out.
//
// An answer grows while it arrives. The parser accepts incomplete text, and
// parseMarkdown can continue from its last result.
//
// Each step looks at a character a fixed number of times, so a hostile text
// cannot stop the view. Do not add a regular expression that can go back
// over a long text.

import type { Kind } from './types'

export type Inline =
  | { t: 'text'; v: string }
  // open: the closing mark has not arrived.
  | { t: 'code'; v: string; open?: boolean }
  | { t: 'br' }
  | { t: 'em' | 'strong' | 'del'; kids: Inline[] }
  // kids is empty when the text of the link is its address.
  | { t: 'link'; kids: Inline[]; url: string }
  | { t: 'image'; alt: string; url: string }

export interface ListItem {
  task?: 'open' | 'done'
  kids: Block[]
}

export type Block =
  | { t: 'p'; kids: Inline[] }
  | { t: 'h'; level: number; kids: Inline[] }
  // open: the closing fence has not arrived.
  | { t: 'code'; lang: string; text: string; open?: boolean }
  | { t: 'quote'; kids: Block[] }
  // loose: the source has empty lines in the list.
  | { t: 'list'; ordered: boolean; start: number; loose: boolean; items: ListItem[] }
  | { t: 'table'; align: Align[]; head: Inline[][]; rows: Inline[][][] }
  | { t: 'hr' }

export type Align = '' | 'left' | 'center' | 'right'

export interface MarkdownDoc {
  text: string
  open: boolean
  blocks: Block[]
  // The first blocks cannot change when the text grows. stable is their
  // number, and offset is the place in the text where the next one starts.
  stable: number
  offset: number
}

// Lists and quotes in each other, and bold and italic in each other. The
// limits protect the stack of the parser and of the view.
const MAX_DEPTH = 8
const MAX_INLINE = 12
// A table with more columns is text. Without the limit, short rows below a
// very wide header would make millions of cells.
const MAX_COLUMNS = 32

// parseMarkdown reads a text. open tells that more text will arrive. With
// the last result in prev, the blocks that cannot change stay the same
// objects, so the view updates only the end of the answer.
export function parseMarkdown(text: string, open = false, prev?: MarkdownDoc): MarkdownDoc {
  if (prev && prev.text === text && prev.open === open) return prev
  const grow = prev && prev.stable > 0 && text.startsWith(prev.text)
  const kept = grow ? prev.blocks.slice(0, prev.stable) : []
  const offset = grow ? prev.offset : 0
  const raw = text.slice(offset).split('\n')
  const starts: number[] = []
  const blocks = parseBlocks(raw.map((l) => visible(noReturn(l))), 0, open, starts)

  // The start of a block is final when its first line and the line after it
  // are complete. The second line is necessary: it can make a table from
  // the first one.
  const complete = raw.length - 1
  let last = starts.length - 1
  while (last > 0 && starts[last] + 1 >= complete) last--
  let stable = kept.length
  let next = offset
  if (last > 0) {
    stable += last
    for (let i = 0; i < starts[last]; i++) next += raw[i].length + 1
  }
  return { text, open, blocks: [...kept, ...blocks], stable, offset: next }
}

// Characters that change the order of a text or that nobody can see. In a
// command, they can hide what the command does, and a terminal can read a
// carriage return as the Enter key. Each one becomes a visible mark. The
// length of the text stays the same.
const HIDDEN =
  /[\u0000-\u0008\u000b-\u001f\u007f-\u009f\u00ad\u034f\u061c\u115f\u1160\u180e\u200b\u200e\u200f\u2028-\u202e\u2060-\u2069\u3164\ufeff\uffa0\u{e0000}-\u{e007f}\u{e0100}-\u{e01ef}]/gu

function visible(s: string): string {
  return s.replace(HIDDEN, (c) => '\ufffd'.repeat(c.length))
}

// cleanText makes a text safe to copy: what the user pastes is what the
// view shows.
export function cleanText(s: string): string {
  return visible(s.replaceAll('\r\n', '\n'))
}

function noReturn(line: string): string {
  return line.endsWith('\r') ? line.slice(0, -1) : line
}

// ---- Blocks ----

// The number of columns of white space at the start of a line. A tab has
// four columns.
function indentOf(line: string): number {
  let n = 0
  for (let i = 0; i < line.length; i++) {
    if (line[i] === ' ') n++
    else if (line[i] === '\t') n += 4
    else break
  }
  return n
}

// Remove white space at the start of a line, up to a number of columns.
function strip(line: string, columns: number): string {
  let i = 0
  while (columns > 0 && i < line.length) {
    if (line[i] === ' ') columns--
    else if (line[i] === '\t') columns -= 4
    else break
    i++
  }
  return line.slice(i)
}

interface Fence {
  mark: string
  len: number
  indent: number
  lang: string
}

function fenceOf(line: string): Fence | null {
  const s = line.trim()
  const mark = s[0]
  if (mark !== '`' && mark !== '~') return null
  let len = 0
  while (s[len] === mark) len++
  if (len < 3) return null
  const info = s.slice(len).trim()
  if (mark === '`' && info.includes('`')) return null
  return { mark, len, indent: indentOf(line), lang: /^[\w+#.-]{0,20}/.exec(info)![0] }
}

function closesFence(line: string, f: Fence): boolean {
  const s = line.trim()
  if (s.length < f.len) return false
  for (const c of s) if (c !== f.mark) return false
  return true
}

function isRule(line: string): boolean {
  let mark = ''
  let n = 0
  for (const c of line) {
    if (c === ' ' || c === '\t') continue
    if (c !== '-' && c !== '*' && c !== '_') return false
    if (mark && c !== mark) return false
    mark = c
    n++
  }
  return n >= 3
}

interface Marker {
  ordered: boolean
  num: number
  // The bullet, or the character after the number. Another one starts
  // another list.
  mark: string
  indent: number
  // The text of the item, and its column.
  text: string
  column: number
}

const MARKER = /^[ \t]*(?:([-*+])|(\d{1,9})([.)]))(?=[ \t]|$)/

function markerOf(line: string): Marker | null {
  const m = MARKER.exec(line)
  if (!m) return null
  const rest = line.slice(m[0].length)
  const indent = indentOf(line)
  let gap = indentOf(rest)
  if (gap > 4 || rest.trim() === '') gap = 1
  return {
    ordered: !m[1],
    num: m[1] ? 0 : +m[2],
    mark: m[1] ?? m[3],
    indent,
    text: strip(rest, gap),
    column: indent + (m[1] ? 1 : m[2].length + 1) + gap,
  }
}

function headingOf(line: string): { level: number; text: string } | null {
  const s = line.trim()
  let level = 0
  while (s[level] === '#') level++
  if (level < 1 || level > 6 || (s.length > level && s[level] !== ' ' && s[level] !== '\t')) return null
  let text = s.slice(level).trim()
  // The marks at the end of the line are not part of the text.
  let end = text.length
  while (end > 0 && text[end - 1] === '#') end--
  if (end === 0 || text[end - 1] === ' ') text = text.slice(0, end).trimEnd()
  return { level, text }
}

// Tells if a line ends the paragraph above it.
function interrupts(line: string, depth: number): boolean {
  if (fenceOf(line) || headingOf(line) || isRule(line)) return true
  if (depth >= MAX_DEPTH) return false
  if (line.trimStart()[0] === '>') return true
  const m = markerOf(line)
  // "2025." at the start of a line is probably a year at the end of a
  // sentence, so only a list that starts with 1 can follow the text.
  return !!m && !!m.text.trim() && (!m.ordered || m.num === 1)
}

function parseBlocks(lines: string[], depth: number, open: boolean, starts?: number[]): Block[] {
  const out: Block[] = []
  const n = lines.length
  // Tells if a part that ends before line i has the end of a growing text.
  const grows = (i: number) => open && i >= n
  let i = 0
  while (i < n) {
    const line = lines[i]
    if (line.trim() === '') {
      i++
      continue
    }
    starts?.push(i)

    const fence = fenceOf(line)
    if (fence) {
      const body: string[] = []
      let closed = false
      for (i++; i < n && !closed; i++) {
        if (closesFence(lines[i], fence)) closed = true
        else body.push(strip(lines[i], fence.indent))
      }
      if (!closed) {
        // The first characters of the closing fence are not code.
        const end = body.at(-1)?.trim() ?? ''
        if (end === '' || (open && end === fence.mark.repeat(end.length) && end.length < fence.len)) body.pop()
      }
      // While the line of the fence arrives, its language is not complete.
      const lang = open && i >= n && !body.length && lines[n - 1] === line ? '' : fence.lang
      out.push({ t: 'code', lang, text: body.join('\n'), ...(!closed && open ? { open } : {}) })
      continue
    }

    const h = headingOf(line)
    if (h) {
      i++
      out.push({ t: 'h', level: h.level, kids: parseInline(h.text, grows(i)) })
      continue
    }

    if (isRule(line)) {
      i++
      out.push({ t: 'hr' })
      continue
    }

    if (depth < MAX_DEPTH) {
      if (line.trimStart()[0] === '>') {
        const inner: string[] = []
        for (; i < n; i++) {
          const s = lines[i].trimStart()
          if (s[0] !== '>') break
          inner.push(s[1] === ' ' ? s.slice(2) : s.slice(1))
        }
        out.push({ t: 'quote', kids: parseBlocks(inner, depth + 1, grows(i)) })
        continue
      }
      const m = markerOf(line)
      if (m) {
        const list = parseList(lines, i, m, depth, open)
        i = list.end
        out.push(list.block)
        continue
      }
    }

    const columns = tableAt(lines, i, open)
    if (columns) {
      const head = splitCells(line, columns.length)
      const rows: string[][] = []
      for (i += 2; i < n && lines[i].trim() !== '' && !interrupts(lines[i], depth); i++) rows.push(splitCells(lines[i], columns.length))
      const cell = (s: string, last: boolean) => parseInline(s, last, true)
      out.push({
        t: 'table',
        align: columns,
        head: head.map((c, k) => cell(c, !rows.length && grows(i) && k === head.length - 1)),
        rows: rows.map((r, j) => r.map((c, k) => cell(c, j === rows.length - 1 && grows(i) && k === lastCell(r)))),
      })
      continue
    }

    const text = [line.trim()]
    for (i++; i < n && lines[i].trim() !== '' && !interrupts(lines[i], depth) && !tableAt(lines, i, open); i++) text.push(lines[i].trim())
    out.push({ t: 'p', kids: parseInline(text.join('\n'), grows(i)) })
  }
  return out
}

function parseList(lines: string[], at: number, first: Marker, depth: number, open: boolean): { block: Block; end: number } {
  const n = lines.length
  const items: string[][] = []
  let item: Marker = first
  let cur: string[] = []
  let fence: Fence | null = null
  let blank = 0
  let loose = false

  const begin = (m: Marker) => {
    item = m
    cur = [m.text]
    items.push(cur)
    fence = fenceOf(m.text)
  }

  begin(first)
  let i = at + 1
  for (; i < n; i++) {
    const line = lines[i]
    // Code in an item often comes without the indentation of the item.
    if (fence) {
      const s = strip(line, item.column)
      cur.push(s)
      if (closesFence(s, fence)) fence = null
      continue
    }
    if (line.trim() === '') {
      blank++
      continue
    }
    // Two spaces are enough for a line that belongs to the item, also
    // below a number, where the text starts in the fourth column.
    if (indentOf(line) >= Math.min(item.column, item.indent + 2)) {
      if (blank) loose = true
      for (; blank > 0; blank--) cur.push('')
      const s = strip(line, item.column)
      cur.push(s)
      fence = fenceOf(s)
      continue
    }
    const m = isRule(line) ? null : markerOf(line)
    if (m && m.ordered === first.ordered && m.mark === first.mark) {
      if (blank) loose = true
      blank = 0
      begin(m)
      continue
    }
    // Text directly below an item continues the item.
    if (!blank && !m && !interrupts(line, depth)) {
      cur.push(line)
      continue
    }
    break
  }

  return {
    end: i,
    block: {
      t: 'list',
      ordered: first.ordered,
      start: first.num,
      loose,
      items: items.map((ls, k) => {
        const task = /^\[([ xX])\](?=\s|$)/.exec(ls[0])
        if (task) ls[0] = ls[0].slice(3).trimStart()
        const kids = parseBlocks(ls, depth + 1, open && i >= n && k === items.length - 1)
        return task ? { task: task[1] === ' ' ? 'open' : 'done', kids } : { kids }
      }),
    },
  }
}

// ---- Tables ----

// Returns the alignment of the columns if a table starts at line i. The
// second line of a table has only dashes, colons and bars. While the text
// grows, a line that starts with a bar is a table before its second line
// arrives, so that the view does not show the bars first.
function tableAt(lines: string[], i: number, open: boolean): Align[] | null {
  if (!lines[i].includes('|')) return null
  const n = lines.length
  const second = i + 1 < n ? lines[i + 1].trim() : ''
  const marks = onlyMarks(second)
  if (open && i + 2 >= n && marks && lines[i].trimStart()[0] === '|') {
    const count = splitCells(lines[i]).length
    return count <= MAX_COLUMNS ? new Array<Align>(count).fill('') : null
  }
  if (!marks || !second.includes('-')) return null
  const cells = splitCells(second)
  if (cells.length > MAX_COLUMNS || cells.length !== splitCells(lines[i]).length) return null
  // One column without a bar is a rule or a list, not a table.
  if (cells.length === 1 && !second.includes('|')) return null
  const align: Align[] = []
  for (const c of cells) {
    const left = c[0] === ':'
    const right = c.length > 1 && c.at(-1) === ':'
    const dashes = c.slice(left ? 1 : 0, right ? -1 : undefined)
    if (!dashes || dashes !== '-'.repeat(dashes.length)) return null
    align.push(left && right ? 'center' : right ? 'right' : left ? 'left' : '')
  }
  return align
}

function onlyMarks(s: string): boolean {
  for (const c of s) if (c !== '-' && c !== '|' && c !== ':' && c !== ' ' && c !== '\t') return false
  return true
}

// Split a row at its bars. "\|" is a bar in the text of a cell. With count,
// the row gets this number of cells.
function splitCells(line: string, count = 0): string[] {
  const s = line.trim()
  const out: string[] = []
  let cell = ''
  let from = s[0] === '|' ? 1 : 0
  let i = from
  for (; i < s.length; i++) {
    if (s[i] === '\\' && s[i + 1] === '|') {
      cell += s.slice(from, i)
      from = ++i
    } else if (s[i] === '|') {
      out.push((cell + s.slice(from, i)).trim())
      cell = ''
      from = i + 1
    }
  }
  // A bar at the end closes the last cell.
  if (from < s.length || cell || !out.length) out.push((cell + s.slice(from)).trim())
  if (count) {
    out.length = Math.min(out.length, count)
    while (out.length < count) out.push('')
  }
  return out
}

function lastCell(row: string[]): number {
  let k = row.length - 1
  while (k > 0 && !row[k]) k--
  return k
}

// ---- Text ----

// A run of marks for bold, italic or strikethrough.
interface Delim {
  t: 'delim'
  mark: string
  // The number of marks at the start, and the number that has no pair.
  len: number
  n: number
  opens: boolean
  closes: boolean
  // The elements that start here, the inner one first.
  begin: ('em' | 'strong' | 'del')[]
  // The number of elements that end here.
  end: number
}

type Token = Inline | Delim

const SPECIAL = /[\\`*_~[\]!<&\n]/g
const PUNCT = /[\p{P}\p{S}]/u
const ADDRESS = /<(https?:\/\/[^\s<>]*)>/y
const BREAK = /<br\s*\/?>/iy
const ENTITY = /&(amp|lt|gt|quot|#39|nbsp);/y
const ENTITIES: Record<string, string> = { amp: '&', lt: '<', gt: '>', quot: '"', '#39': "'", nbsp: '\u00a0' }

function stickyMatch(re: RegExp, s: string, at: number): RegExpExecArray | null {
  re.lastIndex = at
  return re.exec(s)
}

function isSpace(c: string | undefined): boolean {
  return c === undefined || c.trim() === ''
}

function parseInline(s: string, open: boolean, inTable = false): Inline[] {
  const toks: Token[] = []
  const delims: Delim[] = []
  const brackets: { tok: number; delim: number; image: boolean }[] = []
  // A link cannot be in a link: the brackets below this index are text.
  let linkFloor = 0
  let ticks: Ticks | null = null
  let from = 0
  let i = 0
  const text = (v: string) => toks.push({ t: 'text', v })
  // Put a token for the characters from p to end.
  const put = (p: number, end: number, tok?: Token) => {
    if (p > from) text(s.slice(from, p))
    if (tok) toks.push(tok)
    from = i = end
  }

  for (;;) {
    const p = stickyMatch(SPECIAL, s, i)?.index ?? -1
    if (p < 0) break
    i = p + 1
    const c = s[p]
    if (c === '\n') put(p, p + 1, { t: 'br' })
    else if (c === '\\') {
      const e = s[p + 1]
      if (e === '\n') put(p, p + 2, { t: 'br' })
      else if (e && e < '\x7f' && PUNCT.test(e)) put(p, p + 2, { t: 'text', v: e })
    } else if (c === '`') {
      let end = p + 1
      while (s[end] === '`') end++
      ticks ??= new Ticks(s)
      const close = ticks.next(end - p, end)
      if (close >= 0) put(p, close + end - p, { t: 'code', v: codeText(s.slice(end, close)) })
      else if (open && end < s.length) put(p, s.length, { t: 'code', v: codeText(s.slice(end)), open })
      else i = end
    } else if (c === '*' || c === '_' || c === '~') {
      let end = p + 1
      while (s[end] === c) end++
      const len = end - p
      i = end
      // "~5" is a usual way to write "about 5", so one mark is text.
      if (c === '~' && len !== 2) continue
      const before = s[p - 1]
      const after = s[end]
      const pBefore = before !== undefined && PUNCT.test(before)
      const pAfter = after !== undefined && PUNCT.test(after)
      const left = !isSpace(after) && (!pAfter || isSpace(before) || pBefore)
      const right = !isSpace(before) && (!pBefore || isSpace(after) || pAfter)
      const d: Delim = {
        t: 'delim',
        mark: c,
        len,
        n: len,
        // An underscore in a word ("kube_pod_info") is text.
        opens: left && (c !== '_' || !right || pBefore),
        closes: right && (c !== '_' || !left || pAfter),
        begin: [],
        end: 0,
      }
      if (!d.opens && !d.closes) continue
      put(p, end, d)
      delims.push(d)
    } else if (c === '[' || (c === '!' && s[p + 1] === '[')) {
      const image = c === '!'
      put(p, p + (image ? 2 : 1))
      brackets.push({ tok: toks.length, delim: delims.length, image })
      text(image ? '![' : '[')
    } else if (c === ']') {
      const b = brackets.pop()
      if (!b) continue
      const dead = !b.image && brackets.length < linkFloor
      linkFloor = Math.min(linkFloor, brackets.length)
      const dest = !dead && s[p + 1] === '(' ? destination(s, p + 2) : null
      if (!dest) continue
      put(p, dest.end)
      const inner = toks.splice(b.tok).slice(1)
      pair(delims.splice(b.delim), false)
      const kids = tree(inner)
      const label = plainInline(kids)
      if (b.image) toks.push({ t: 'image', alt: label, url: dest.url })
      else {
        toks.push({ t: 'link', kids: label === dest.url ? [] : kids, url: dest.url })
        linkFloor = brackets.length
      }
    } else if (c === '<') {
      const a = stickyMatch(ADDRESS, s, p)
      if (a) put(p, p + a[0].length, { t: 'link', kids: [], url: a[1] })
      else if (inTable) {
        // Markdown has no other way to write a line break in a cell.
        const b = stickyMatch(BREAK, s, p)
        if (b) put(p, p + b[0].length, { t: 'br' })
      }
    } else if (c === '&') {
      const e = stickyMatch(ENTITY, s, p)
      if (e) put(p, p + e[0].length, { t: 'text', v: ENTITIES[e[1]] })
    }
  }
  if (from < s.length) text(s.slice(from))
  pair(delims, open)
  return tree(toks)
}

// The runs of backticks in a text, by length. A search for each opening
// run would read the rest of the text again and again.
class Ticks {
  private runs = new Map<number, number[]>()

  constructor(s: string) {
    for (const m of s.matchAll(/`+/g)) {
      const list = this.runs.get(m[0].length)
      if (list) list.push(m.index)
      else this.runs.set(m[0].length, [m.index])
    }
    for (const list of this.runs.values()) list.reverse()
  }

  // The next run with this length from a position. The positions of the
  // calls must go up.
  next(len: number, from: number): number {
    const list = this.runs.get(len)
    while (list?.length && list[list.length - 1] < from) list.pop()
    return list?.at(-1) ?? -1
  }
}

// One space on each side of the code is not part of it: `` `a` ``.
function codeText(s: string): string {
  const v = s.replaceAll('\n', ' ')
  return v.length > 2 && v[0] === ' ' && v.at(-1) === ' ' && v.trim() ? v.slice(1, -1) : v
}

// The address of a link or an image: from the character after "(" to the
// character after ")".
function destination(s: string, at: number): { url: string; end: number } | null {
  let i = at
  const space = () => {
    while (i < s.length && isSpace(s[i])) i++
  }
  space()
  let url = ''
  if (s[i] === '<') {
    const start = ++i
    while (i < s.length && s[i] !== '>' && s[i] !== '<' && s[i] !== '\n') i++
    if (s[i] !== '>') return null
    url = s.slice(start, i++)
  } else {
    const start = i
    let depth = 0
    for (; i < s.length && !isSpace(s[i]); i++) {
      if (s[i] === '(') {
        // The limit also stops the search in a text such as "[a]([a]([a](".
        if (++depth > 4) return null
      } else if (s[i] === ')' && --depth < 0) break
    }
    url = s.slice(start, i)
  }
  space()
  const quote = s[i]
  if (quote === '"' || quote === "'") {
    i = s.indexOf(quote, i + 1) + 1
    if (!i) return null
    space()
  }
  return s[i] === ')' ? { url, end: i + 1 } : null
}

// Find the pairs of marks. This is the algorithm of the CommonMark
// specification. bottom keeps where a search without a result started, so
// that the next search does not look at the same marks again.
function pair(delims: Delim[], open: boolean) {
  const stack: { d: Delim; at: number }[] = []
  const bottom = new Map<string, number>()
  delims.forEach((d, at) => {
    const key = d.mark + d.opens + (d.len % 3)
    while (d.closes && d.n > 0) {
      const low = bottom.get(key) ?? -1
      let j = stack.length - 1
      while (j >= 0 && stack[j].at > low && !fits(stack[j].d, d)) j--
      if (j < 0 || stack[j].at <= low) {
        bottom.set(key, at - 1)
        break
      }
      // The marks between the two have no pair: they are text.
      stack.length = j + 1
      const o = stack[j].d
      const two = o.n >= 2 && d.n >= 2
      o.begin.push(d.mark === '~' ? 'del' : two ? 'strong' : 'em')
      d.end++
      o.n -= two ? 2 : 1
      d.n -= two ? 2 : 1
      if (!o.n) stack.pop()
    }
    if (d.opens && d.n > 0) stack.push({ d, at })
  })
  // While the text grows, bold text is bold before its end arrives.
  if (!open) return
  for (const { d } of stack) {
    if (d.mark !== '*' || d.n < 2) continue
    d.begin.push('strong')
    d.n -= 2
  }
}

function fits(o: Delim, c: Delim): boolean {
  if (o.mark !== c.mark) return false
  const both = o.closes || c.opens
  return !both || (o.len + c.len) % 3 !== 0 || (o.len % 3 === 0 && c.len % 3 === 0)
}

function tree(toks: Token[]): Inline[] {
  const root: Inline[] = []
  const stack = [root]
  let cur = root
  const add = (node: Inline) => {
    const last = cur.at(-1)
    if (node.t === 'text' && last?.t === 'text') cur[cur.length - 1] = { t: 'text', v: last.v + node.v }
    else cur.push(node)
  }
  for (const k of toks) {
    if (k.t !== 'delim') {
      add(k)
      continue
    }
    for (let j = 0; j < k.end && stack.length > 1; j++) {
      stack.pop()
      cur = stack[stack.length - 1]
    }
    if (k.n) add({ t: 'text', v: k.mark.repeat(k.n) })
    for (let j = k.begin.length - 1; j >= 0; j--) {
      if (stack.length <= MAX_INLINE) {
        const node = { t: k.begin[j], kids: [] as Inline[] }
        cur.push(node)
        cur = node.kids
      }
      stack.push(cur)
    }
  }
  return root
}

// ---- Plain text ----

function plainInline(list: Inline[]): string {
  let s = ''
  for (const k of list) {
    if (k.t === 'text' || k.t === 'code') s += k.v
    else if (k.t === 'br') s += ' '
    else if (k.t === 'image') s += k.alt
    else s += k.t === 'link' && !k.kids.length ? k.url : plainInline(k.kids)
  }
  return s
}

// The text of an answer without marks, for a screen reader.
export function plainText(blocks: Block[]): string {
  const out: string[] = []
  for (const b of blocks) {
    if (b.t === 'p' || b.t === 'h') out.push(plainInline(b.kids))
    else if (b.t === 'code') out.push(b.text)
    else if (b.t === 'quote') out.push(plainText(b.kids))
    else if (b.t === 'list') for (const it of b.items) out.push(plainText(it.kids))
    else if (b.t === 'table') for (const r of [b.head, ...b.rows]) out.push(r.map(plainInline).join(', '))
  }
  return out.join('\n')
}

// ---- References to objects ----

export interface ObjectLink {
  kind: Kind
  namespace: string
  name: string
}

export type KindIndex = Map<string, Kind>

// All names of the kinds: "deployments.apps", "deployments", "deployment",
// "deployment.apps" and "deploy". Two kinds can have the same name. Then a
// kind of the core group comes first, then the other kinds of Kubernetes. A
// name that only custom kinds share points to none of them.
export function kindIndex(kinds: Kind[]): KindIndex {
  const out: KindIndex = new Map()
  const unclear = new Set<string>()
  const add = (name: string, k: Kind) => {
    const key = name.toLowerCase()
    const old = out.get(key)
    if (!old) out.set(key, k)
    else if (old.key !== k.key && old.custom && k.custom) unclear.add(key)
  }
  for (const k of kinds) out.set(k.key.toLowerCase(), k)
  const rank = (k: Kind) => (k.custom ? 2 : k.group ? 1 : 0)
  for (const k of [...kinds].sort((a, b) => rank(a) - rank(b))) {
    add(k.resource, k)
    add(k.kind, k)
    if (k.group) add(`${k.kind}.${k.group}`, k)
    for (const s of k.shortNames ?? []) add(s, k)
  }
  for (const u of unclear) out.delete(u)
  return out
}

const NAMESPACE = /^[a-z0-9][a-z0-9-]{0,62}$/
// The names of roles can have capitals and colons ("system:node").
const NAME = /^[A-Za-z0-9][A-Za-z0-9._:-]{0,252}$/

// parseObjectRef reads the references that the AI writes as inline code:
// "deployment/shop/api" (kind, namespace, name), or "node/worker-1" for a
// kind without namespaces. It returns null for all other texts.
export function parseObjectRef(text: string, kinds: KindIndex): ObjectLink | null {
  if (text.length > 400) return null
  const parts = text.split('/')
  if (parts.length !== 2 && parts.length !== 3) return null
  const kind = kinds.get(parts[0].toLowerCase())
  if (!kind || kind.namespaced !== (parts.length === 3)) return null
  const name = parts[parts.length - 1]
  const namespace = kind.namespaced ? parts[1] : ''
  if (!NAME.test(name) || (kind.namespaced && !NAMESPACE.test(namespace))) return null
  return { kind, namespace, name }
}

// stepText tells what the AI reads now. The names of the tools and the form
// of the detail ("deployment shop/api", "pods in shop", "in all namespaces")
// come from aitools.go. The AI can write a kind in many ways, so this shows
// one name for each kind.
export function stepText(tool: string, detail: string, kinds: KindIndex): string {
  const d = detail.trim()
  const many = d.replace(/^\S+(?= in )/, (k) => kinds.get(k)?.resource ?? k)
  const single = d.replace(/^\S+(?= )/, (k) => kinds.get(k)?.kind.toLowerCase() ?? k)
  switch (tool) {
    case 'list_findings':
      return d ? `Read the ${d} findings` : 'Read the findings'
    case 'list_kinds':
      return 'Read the list of kinds'
    case 'list_objects':
      return `Listed ${many || 'objects'}`
    case 'get_object':
      return `Read ${single || 'an object'}`
    case 'get_events':
      if (!d || d.startsWith('in ')) return `Read the events ${d}`.trim()
      return `Read the events of ${/^\S+ in /.test(d) ? many : single}`
    case 'get_capacity':
      return 'Read the capacity of the nodes'
    case 'get_logs':
      return `Read the log of ${d || 'a pod'}`
  }
  // A new tool that this list does not have yet.
  return `Read ${d || tool.replaceAll('_', ' ')}`
}
