// Turns raw container log lines into structured records. It understands
// JSON logs (zap, logrus, pino, slog, ECS), logfmt, klog, HTTP access logs
// and plain text with a level word.
//
// A record is small: it has the line and a short summary of it. The view
// keeps thousands of records, and one line can be a JSON document of one
// megabyte, so a record does not keep the parsed document. lineValue()
// parses the line again when the user opens it.

import { parseJson } from './json.ts'

export type Level = 'fatal' | 'error' | 'warn' | 'info' | 'debug' | 'trace' | ''

export interface LogRecord {
  id: number
  container: string
  // The pod, in the logs of many pods. If not, it is empty.
  pod: string
  // The line without the kubelet timestamp. It can have ANSI color codes.
  raw: string
  // The line without ANSI codes. It is the same string as raw when the line
  // has no codes.
  text: string
  ts: number // kubelet timestamp in ms, 0 if not known
  tsText: string
  level: Level
  // The message, cut to a limit. more is the number of characters that
  // are not in it, and breaks is the number of line breaks in it.
  msg: string
  more: number
  breaks: number
  // A short view of the fields: some fields only, with long values cut.
  fields: [string, string][]
  // The number of fields that are not in the short view. -1: not known,
  // because the line was too large to parse when it came in.
  rest: number
  // The number of all fields, 0 if not known.
  count: number
  // The number of characters of the summary, for the estimate of the height.
  len: number
  // note: a line from Bunting itself, not from the container.
  format: 'json' | 'logfmt' | 'klog' | 'console' | 'http' | 'text' | 'note'
  httpStatus?: number
  // The backend cut the line because it was too long.
  cut?: boolean
}

// The limits of the summary.
const MSG_CHARS = 1200
const TEXT_CHARS = 2000
const FIELD_COUNT = 6
const FIELD_CHARS = 200
const VALUE_CHARS = 72
// A JSON line longer than this is not parsed when it comes in: a parse of
// many large lines would stop the view. Its level and message are found
// with a search at the start of the line.
const BIG_JSON = 32768
const SCAN_CHARS = 8192
// The most characters of a plain line that lineText() returns.
export const OPEN_TEXT_CHARS = 200_000

const ANSI_RE = /\x1b\[[0-9;?]*[ -/]*[@-~]/g

export function stripAnsi(s: string): string {
  return s.indexOf('\x1b') >= 0 ? s.replace(ANSI_RE, '') : s
}

const LEVEL_KEYS = ['level', 'lvl', 'severity', 'loglevel', 'log.level', 'levelname', '@l', 'log_level', 'Level']
const MSG_KEYS = ['msg', 'message', '@m', 'Message', 'event', 'text', '@mt', 'log']
const TIME_KEYS = ['time', 'ts', 'timestamp', '@timestamp', '@t', 't', 'Time', 'date', 'datetime']
// These fields come first in the short view.
const FIRST_KEYS = ['error', 'err', 'exception']

const SHORT_LEVELS: Record<string, string> = { inf: 'info', wrn: 'warn', dbg: 'debug', trc: 'trace', ftl: 'fatal', pnc: 'panic' }

export function normLevel(v: unknown): Level {
  if (typeof v === 'number') {
    // pino numeric levels
    if (v >= 60) return 'fatal'
    if (v >= 50) return 'error'
    if (v >= 40) return 'warn'
    if (v >= 30) return 'info'
    if (v >= 20) return 'debug'
    return 'trace'
  }
  const s0 = String(v ?? '').toLowerCase()
  if (!s0) return ''
  const s = SHORT_LEVELS[s0] ?? s0
  if (s.startsWith('fatal') || s.startsWith('panic') || s.startsWith('crit') || s === 'emerg' || s === 'alert' || s === 'dpanic' || s === 'f')
    return 'fatal'
  if (s.startsWith('err') || s === 'e') return 'error'
  if (s.startsWith('warn') || s === 'w') return 'warn'
  if (s.startsWith('info') || s === 'notice' || s === 'i' || s === 'information') return 'info'
  if (s.startsWith('debug') || s === 'd' || s === 'verbose') return 'debug'
  if (s.startsWith('trace') || s === 't') return 'trace'
  return ''
}

function str(v: unknown): string {
  if (v === null) return 'null'
  if (v === undefined) return ''
  if (typeof v === 'object') return JSON.stringify(v)
  return String(v)
}

function pick(obj: Record<string, any>, keys: string[]): [string, any] | null {
  for (const k of keys) {
    if (k in obj && obj[k] !== undefined && obj[k] !== '') return [k, obj[k]]
  }
  // ECS style: {"log": {"level": "info"}}
  if (keys === LEVEL_KEYS && obj.log && typeof obj.log === 'object' && 'level' in obj.log) return ['log', obj.log.level]
  return null
}

const LOGFMT_PAIR = /([\w.@/\-]+)=("(?:[^"\\]|\\.)*"|[^\s"]*)/g
const LOGFMT_TEST = /^\s*[\w.@/\-]+=(?:"(?:[^"\\]|\\.)*"|[^\s"]*)(?:\s+[\w.@/\-]+=(?:"(?:[^"\\]|\\.)*"|[^\s"]*))+\s*$/
// Console format of zerolog, zap and others: "<time> INF caller > message key=value".
const CONSOLE =
  /^(\d{4}-\d\d-\d\d[T ]\d\d:\d\d:\d\d\S*|\d\d:\d\d:\d\d(?:[.,]\d+)?(?:[AP]M)?)\s+(TRC|DBG|INF|WRN|ERR|FTL|PNC|TRACE|DEBUG|INFO|WARN|WARNING|ERROR|FATAL|PANIC)\s+(.*)$/
const TRAILING_FIELD = /\s([A-Za-z_][\w.\-]*)=("(?:[^"\\]|\\.)*"|[^\s"=]*)$/
const KLOG = /^([IWEF])(\d{4}) (\d{2}:\d{2}:\d{2}\.\d+)\s+(\d+)\s+([^\]\s]+)\]\s?(.*)$/
const HTTP = /"(GET|POST|PUT|DELETE|PATCH|HEAD|OPTIONS|CONNECT|TRACE) ([^\s"]+)[^"]*" (\d{3}) /
// A level word alone or in brackets ("[ERROR]", "WARN:"), or at the end of a
// bracketed tag ("[sink-boot-error]").
const LEVEL_WORD =
  /(?:^|[\s\[(|:])(FATAL|PANIC|CRIT(?:ICAL)?|ERROR|ERR|WARN(?:ING)?|INFO|NOTICE|DEBUG|TRACE)(?=$|[\s\]):|,])|\[[^\]\s]*[-_.](FATAL|PANIC|ERROR|ERR|WARN(?:ING)?|INFO|DEBUG)\]/i
const ERROR_HINT = /\b(failed to|unable to|could not|uncaught exception|traceback \(most recent call last\)|segmentation fault)\b/i
// The level and the message at the start of a large JSON line.
const SCAN_LEVEL = /"(?:level|lvl|severity|loglevel|levelname|log_level|Level|@l)"\s*:\s*(?:"((?:[^"\\]|\\.)*)"|(-?\d+))/
const SCAN_MSG = /"(?:msg|message|@m|Message|event|text|@mt)"\s*:\s*"((?:[^"\\]|\\.)*)("?)/

function unquote(v: string): string {
  if (v.length >= 2 && v[0] === '"' && v[v.length - 1] === '"') {
    try {
      return JSON.parse(v)
    } catch {
      return v.slice(1, -1)
    }
  }
  return v
}

function parseLogfmt(s: string): [string, string][] {
  const out: [string, string][] = []
  LOGFMT_PAIR.lastIndex = 0
  let m: RegExpExecArray | null
  while ((m = LOGFMT_PAIR.exec(s))) out.push([m[1], unquote(m[2])])
  return out
}

// What a line says, before it is made short.
interface Parsed {
  format: LogRecord['format']
  level: Level
  msg: string
  // All fields that are not the level, the message or the time. For a JSON
  // line, obj has them and fields is empty.
  fields: [string, string][]
  obj?: Record<string, unknown>
  skip?: (string | undefined)[]
  httpStatus?: number
  // The line is JSON that was not parsed, because it is large or cut.
  scanned?: boolean
}

function analyze(clean: string, cut: boolean): Parsed {
  const trimmed = clean.trim()

  if (trimmed.charCodeAt(0) === 123) {
    if (cut || trimmed.length > BIG_JSON) {
      if (!cut && !trimmed.endsWith('}')) return plain(clean)
      const head = trimmed.slice(0, SCAN_CHARS)
      const lv = SCAN_LEVEL.exec(head)
      const mg = SCAN_MSG.exec(head)
      if (lv || mg || !cut) {
        let msg = ''
        if (mg) {
          // The message can be longer than the part that was searched.
          msg = unquote('"' + mg[1].replace(/\\$/, '') + '"')
          if (!mg[2]) msg += '…'
        }
        return { format: 'json', level: lv ? normLevel(lv[1] ?? +lv[2]) : '', msg, fields: [], scanned: true }
      }
    } else if (trimmed.endsWith('}')) {
      try {
        const obj = JSON.parse(trimmed)
        if (obj && typeof obj === 'object' && !Array.isArray(obj)) {
          const lv = pick(obj, LEVEL_KEYS)
          const mg = pick(obj, MSG_KEYS)
          const tm = pick(obj, TIME_KEYS)
          return { format: 'json', level: lv ? normLevel(lv[1]) : '', msg: mg ? str(mg[1]) : '', fields: [], obj, skip: [lv?.[0], mg?.[0], tm?.[0]] }
        }
      } catch {
        // Not JSON after all.
      }
    }
  }

  const k = KLOG.exec(clean)
  if (k) {
    let msg = k[6]
    let fields: [string, string][] = []
    if (msg.startsWith('"')) {
      // Structured klog: "message" key="value" ...
      const end = findQuoteEnd(msg)
      if (end > 0) {
        fields = parseLogfmt(msg.slice(end + 1))
        msg = unquote(msg.slice(0, end + 1))
      }
    }
    fields.unshift(['caller', k[5]])
    return { format: 'klog', level: normLevel(k[1]), msg, fields }
  }

  const cm = CONSOLE.exec(clean)
  if (cm) {
    let rest = cm[3]
    const fields: [string, string][] = []
    // zap console: tab separated "caller<TAB>message<TAB>{json}".
    if (rest.includes('\t')) {
      const parts = rest.split('\t')
      if (parts.length > 1 && /^[\w./@-]+:\d+$/.test(parts[0])) fields.push(['caller', parts.shift()!])
      const last = parts[parts.length - 1]
      if (parts.length > 1 && last.startsWith('{') && last.endsWith('}')) {
        try {
          for (const [a, b] of Object.entries(JSON.parse(last))) fields.push([a, str(b)])
          parts.pop()
        } catch {
          // Keep it as text.
        }
      }
      rest = parts.join(' ')
    } else {
      // zerolog console: "caller > message".
      const gt = rest.indexOf(' > ')
      if (gt > 0 && !rest.slice(0, gt).includes(' ')) {
        fields.push(['caller', rest.slice(0, gt)])
        rest = rest.slice(gt + 3)
      }
      const tail: [string, string][] = []
      let m: RegExpExecArray | null
      while ((m = TRAILING_FIELD.exec(rest))) {
        tail.unshift([m[1], unquote(m[2])])
        rest = rest.slice(0, m.index)
      }
      fields.push(...tail)
    }
    return { format: 'console', level: normLevel(cm[2]), msg: rest.trim(), fields }
  }

  if (trimmed.length <= BIG_JSON && LOGFMT_TEST.test(trimmed)) {
    const pairs = parseLogfmt(trimmed)
    const obj: Record<string, string> = {}
    for (const [a, b] of pairs) obj[a] = b
    const lv = pick(obj, LEVEL_KEYS)
    const mg = pick(obj, MSG_KEYS)
    const tm = pick(obj, TIME_KEYS)
    if (lv || mg) {
      const skip = new Set([lv?.[0], mg?.[0], tm?.[0]])
      return { format: 'logfmt', level: lv ? normLevel(lv[1]) : '', msg: mg ? mg[1] : '', fields: pairs.filter(([a]) => !skip.has(a)) }
    }
  }

  const h = HTTP.exec(clean.length > SCAN_CHARS ? clean.slice(0, SCAN_CHARS) : clean)
  if (h) {
    const status = +h[3]
    return { format: 'http', level: status >= 500 ? 'error' : status >= 400 ? 'warn' : 'info', msg: clean, fields: [], httpStatus: status }
  }

  return plain(clean)
}

// A line with no structure. A level word at its start gives the level.
function plain(clean: string): Parsed {
  let level: Level = ''
  const lw = LEVEL_WORD.exec(clean.slice(0, 64))
  if (lw) level = normLevel(lw[1] ?? lw[2])
  else if (ERROR_HINT.test(clean.slice(0, 120))) level = 'error'
  else if (/^(panic:|goroutine \d+ \[|Traceback \(most recent call last\)|Exception in thread|\s+at [\w$.]+\()/.test(clean.slice(0, 120))) level = 'error'
  return { format: 'text', level, msg: clean, fields: [] }
}

// A value in the short view of the fields.
function brief(v: unknown): string {
  if (typeof v === 'string') {
    const s = v.length > VALUE_CHARS ? v.slice(0, VALUE_CHARS) + '…' : v
    return /[\n\r\t]/.test(s) ? s.replace(/[\n\r\t]+/g, ' ') : s
  }
  if (v === null) return 'null'
  if (Array.isArray(v)) return v.length ? `[${v.length}]` : '[]'
  if (typeof v === 'object') {
    for (const _ in v) return '{…}'
    return '{}'
  }
  return String(v)
}

// An integer with more than 15 digits (a trace id, a snowflake id) does not
// keep its digits as a JavaScript number. The row shows the digits of the
// line. The tree of the line does the same, see parseJson.
const integerOfKey = new Map<string, RegExp>()

function exactInteger(text: string, key: string, v: number): string {
  let re = integerOfKey.get(key)
  if (!re) {
    re = new RegExp(`"${key.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')}"\\s*:\\s*(-?\\d+)(?=\\s*[,}])`)
    if (integerOfKey.size < 200) integerOfKey.set(key, re)
  }
  const m = re.exec(text)
  return m && Number(m[1]) === v ? m[1] : String(v)
}

let seq = 0

export function parseLine(container: string, line: string, cut = false, pod = ''): LogRecord {
  let ts = 0
  let tsText = ''
  let body = line
  // The kubelet adds an RFC 3339 timestamp when we ask for timestamps.
  const sp = line.indexOf(' ')
  if (sp > 18 && sp < 40 && line.charCodeAt(4) === 45 && line[10] === 'T') {
    const t = Date.parse(line.slice(0, sp))
    if (!isNaN(t)) {
      ts = t
      tsText = line.slice(0, sp)
      body = line.slice(sp + 1)
    }
  }
  const clean = stripAnsi(body)
  const p = analyze(clean, cut)

  const max = p.format === 'text' || p.format === 'http' ? TEXT_CHARS : MSG_CHARS
  const msg = p.msg.length > max ? p.msg.slice(0, max) : p.msg
  let breaks = 0
  for (let i = msg.indexOf('\n'); i >= 0; i = msg.indexOf('\n', i + 1)) breaks++

  const fields: [string, string][] = []
  let count = 0
  let len = msg.length
  let used = 0
  const add = (k: string, v: unknown): boolean => {
    if (fields.length >= FIELD_COUNT || used >= FIELD_CHARS) return false
    const b = typeof v === 'number' && Number.isInteger(v) && !Number.isSafeInteger(v) ? exactInteger(clean, k, v) : brief(v)
    fields.push([k, b])
    used += k.length + b.length + 2
    return true
  }
  if (p.obj) {
    const obj = p.obj
    const skip = p.skip!
    const first = FIRST_KEYS.filter((k) => obj[k] !== undefined && obj[k] !== null && obj[k] !== '' && !skip.includes(k))
    for (const k of first) add(k, obj[k])
    for (const k in obj) {
      if (skip.includes(k)) continue
      count++
      if (!first.includes(k)) add(k, obj[k])
    }
  } else {
    count = p.fields.length
    for (const [k, v] of p.fields) if (!add(k, v)) break
  }
  len += used

  const rec: LogRecord = {
    id: ++seq,
    container,
    pod,
    raw: body,
    text: clean,
    ts,
    tsText,
    level: p.level,
    msg,
    more: p.msg.length - msg.length,
    breaks,
    fields,
    rest: p.scanned ? -1 : count - fields.length,
    count,
    len,
    format: p.format,
  }
  if (p.httpStatus) rec.httpStatus = p.httpStatus
  if (cut) rec.cut = true
  return rec
}

// A line that Bunting adds to the list, for example to show a gap. A note
// with the level info tells of a usual event, such as a new pod.
export function noteLine(text: string, level: Level = ''): LogRecord {
  return { id: ++seq, container: '', pod: '', raw: text, text, ts: 0, tsText: '', level, msg: text, more: 0, breaks: 0, fields: [], rest: 0, count: 0, len: text.length, format: 'note' }
}

// True if the user can open the line to see more than the summary shows.
export function canOpen(r: LogRecord): boolean {
  return r.format !== 'note' && (r.count > 0 || r.rest !== 0 || r.more > 0)
}

// The structured content of a line, for the tree that shows an open line.
// For a JSON line this is the document. For other formats it is an object
// made from the fields. null: the line has no structure (or it is JSON
// that is not complete), and the view shows lineText().
export function lineValue(r: LogRecord): Record<string, unknown> | null {
  if (r.format === 'json') {
    try {
      const v = parseJson(r.text.trim())
      return v && typeof v === 'object' ? (v as Record<string, unknown>) : null
    } catch {
      return null
    }
  }
  if (r.format === 'text' || r.format === 'http' || r.format === 'note') return null
  const p = analyze(r.text, false)
  if (!p.fields.length) return null
  const out: Record<string, unknown> = {}
  if (p.msg) out.message = p.msg
  for (const [k, v] of p.fields) out[k] = v
  return out
}

// The text of an open line that has no structure.
export function lineText(r: LogRecord): string {
  return r.text.length > OPEN_TEXT_CHARS ? r.text.slice(0, OPEN_TEXT_CHARS) : r.text
}

function findQuoteEnd(s: string): number {
  for (let i = 1; i < s.length; i++) {
    if (s[i] === '\\') {
      i++
      continue
    }
    if (s[i] === '"') return i
  }
  return -1
}

// ANSI colors to HTML, for the raw view. Text is escaped first.
const ANSI_COLORS = ['#5c6370', '#f26065', '#46c98b', '#f0b440', '#78aeff', '#c678dd', '#56b6c2', '#d7dae0']

export function escapeHtml(s: string): string {
  return s.replace(/[&<>"]/g, (c) => (c === '&' ? '&amp;' : c === '<' ? '&lt;' : c === '>' ? '&gt;' : '&quot;'))
}

// max cuts the text. The cut is not in the middle of a color code.
export function ansiToHtml(s: string, max = 0): string {
  if (max > 0 && s.length > max) s = s.slice(0, max).replace(/\x1b(?:\[[0-9;?]*)?$/, '')
  if (s.indexOf('\x1b') < 0) return escapeHtml(s)
  let out = ''
  let open = false
  let last = 0
  const re = /\x1b\[([0-9;]*)m/g
  let m: RegExpExecArray | null
  while ((m = re.exec(s))) {
    out += escapeHtml(stripAnsi(s.slice(last, m.index)))
    last = m.index + m[0].length
    const codes = m[1].split(';').map((x) => +x || 0)
    if (open) {
      out += '</span>'
      open = false
    }
    let style = ''
    for (const c of codes) {
      if (c >= 30 && c <= 37) style += `color:${ANSI_COLORS[c - 30]};`
      else if (c >= 90 && c <= 97) style += `color:${ANSI_COLORS[c - 90]};`
      else if (c === 1) style += 'font-weight:600;'
      else if (c === 2) style += 'opacity:.7;'
      else if (c === 3) style += 'font-style:italic;'
      else if (c === 4) style += 'text-decoration:underline;'
    }
    if (style) {
      out += `<span style="${style}">`
      open = true
    }
  }
  out += escapeHtml(stripAnsi(s.slice(last)))
  if (open) out += '</span>'
  return out
}
