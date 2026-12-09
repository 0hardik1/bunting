// Turns raw container log lines into structured records. It understands
// JSON logs (zap, logrus, pino, slog, ECS), logfmt, klog, HTTP access logs
// and plain text with a level word.

export type Level = 'fatal' | 'error' | 'warn' | 'info' | 'debug' | 'trace' | ''

export interface LogRecord {
  id: number
  container: string
  raw: string // the line without the kubelet timestamp
  ts: number // kubelet timestamp in ms, 0 if not known
  tsText: string
  level: Level
  msg: string
  fields: [string, string][]
  format: 'json' | 'logfmt' | 'klog' | 'console' | 'http' | 'text'
  json?: unknown
  httpStatus?: number
  lower: string // for filters
}

const ANSI_RE = /\x1b\[[0-9;?]*[ -/]*[@-~]/g

export function stripAnsi(s: string): string {
  return s.indexOf('\x1b') >= 0 ? s.replace(ANSI_RE, '') : s
}

const LEVEL_KEYS = ['level', 'lvl', 'severity', 'loglevel', 'log.level', 'levelname', '@l', 'log_level', 'Level']
const MSG_KEYS = ['msg', 'message', '@m', 'Message', 'event', 'text', '@mt', 'log']
const TIME_KEYS = ['time', 'ts', 'timestamp', '@timestamp', '@t', 't', 'Time', 'date', 'datetime']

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

let seq = 0

export function parseLine(container: string, line: string): LogRecord {
  let ts = 0
  let tsText = ''
  let body = line
  // The kubelet adds an RFC 3339 timestamp when we ask for timestamps.
  const sp = line.indexOf(' ')
  if (sp > 18 && line.charCodeAt(4) === 45 && line[10] === 'T') {
    const t = Date.parse(line.slice(0, sp))
    if (!isNaN(t)) {
      ts = t
      tsText = line.slice(0, sp)
      body = line.slice(sp + 1)
    }
  }
  const clean = stripAnsi(body)
  const rec: LogRecord = {
    id: ++seq,
    container,
    raw: body,
    ts,
    tsText,
    level: '',
    msg: clean,
    fields: [],
    format: 'text',
    lower: clean.toLowerCase(),
  }
  const trimmed = clean.trim()

  if (trimmed.startsWith('{') && trimmed.endsWith('}')) {
    try {
      const obj = JSON.parse(trimmed)
      if (obj && typeof obj === 'object' && !Array.isArray(obj)) {
        rec.format = 'json'
        rec.json = obj
        const lv = pick(obj, LEVEL_KEYS)
        const mg = pick(obj, MSG_KEYS)
        const tm = pick(obj, TIME_KEYS)
        rec.level = lv ? normLevel(lv[1]) : ''
        rec.msg = mg ? str(mg[1]) : ''
        const skip = new Set([lv?.[0], mg?.[0], tm?.[0]])
        for (const [k, v] of Object.entries(obj)) {
          if (skip.has(k)) continue
          if (k === 'log' && lv?.[0] === 'log') continue
          rec.fields.push([k, str(v)])
        }
        if (!rec.msg && rec.fields.length) rec.msg = ''
        return rec
      }
    } catch {
      // Not JSON after all.
    }
  }

  const k = KLOG.exec(clean)
  if (k) {
    rec.format = 'klog'
    rec.level = normLevel(k[1])
    let rest = k[6]
    if (rest.startsWith('"')) {
      // Structured klog: "message" key="value" ...
      const end = findQuoteEnd(rest)
      if (end > 0) {
        rec.msg = unquote(rest.slice(0, end + 1))
        rest = rest.slice(end + 1)
        rec.fields = parseLogfmt(rest)
      } else rec.msg = rest
    } else rec.msg = rest
    rec.fields.unshift(['caller', k[5]])
    return rec
  }

  const cm = CONSOLE.exec(clean)
  if (cm) {
    rec.format = 'console'
    rec.level = normLevel(cm[2])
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
    rec.msg = rest.trim()
    rec.fields = fields
    return rec
  }

  if (LOGFMT_TEST.test(trimmed)) {
    const pairs = parseLogfmt(trimmed)
    const obj: Record<string, string> = {}
    for (const [a, b] of pairs) obj[a] = b
    const lv = pick(obj, LEVEL_KEYS)
    const mg = pick(obj, MSG_KEYS)
    const tm = pick(obj, TIME_KEYS)
    if (lv || mg) {
      rec.format = 'logfmt'
      rec.level = lv ? normLevel(lv[1]) : ''
      rec.msg = mg ? mg[1] : ''
      const skip = new Set([lv?.[0], mg?.[0], tm?.[0]])
      rec.fields = pairs.filter(([a]) => !skip.has(a))
      return rec
    }
  }

  const h = HTTP.exec(clean)
  if (h) {
    rec.format = 'http'
    const status = +h[3]
    rec.httpStatus = status
    rec.level = status >= 500 ? 'error' : status >= 400 ? 'warn' : 'info'
    return rec
  }

  const lw = LEVEL_WORD.exec(clean.slice(0, 64))
  if (lw) rec.level = normLevel(lw[1] ?? lw[2])
  else if (ERROR_HINT.test(clean.slice(0, 120))) rec.level = 'error'
  else if (/^(panic:|goroutine \d+ \[|Traceback \(most recent call last\)|Exception in thread|\s+at [\w$.]+\()/.test(clean))
    rec.level = 'error'
  return rec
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

export function ansiToHtml(s: string): string {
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
