export function age(ts: string | undefined | null, now = Date.now()): string {
  if (!ts) return ''
  const t = Date.parse(ts)
  if (isNaN(t)) return ''
  return duration((now - t) / 1000)
}

export function duration(sec: number): string {
  if (sec < 0) sec = 0
  if (sec < 60) return `${Math.floor(sec)}s`
  const m = Math.floor(sec / 60)
  if (m < 60) return `${m}m`
  const h = Math.floor(m / 60)
  if (h < 24) return m % 60 && h < 10 ? `${h}h${m % 60}m` : `${h}h`
  const d = Math.floor(h / 24)
  if (d < 365) return h % 24 && d < 10 ? `${d}d${h % 24}h` : `${d}d`
  const y = Math.floor(d / 365)
  return d % 365 ? `${y}y${d % 365}d` : `${y}y`
}

export function bytes(n: number): string {
  if (!n) return '0'
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB']
  let i = 0
  while (n >= 1024 && i < units.length - 1) {
    n /= 1024
    i++
  }
  return `${n >= 100 || i === 0 ? n.toFixed(0) : n.toFixed(n >= 10 ? 1 : 2)} ${units[i]}`
}

export function cores(n: number): string {
  if (!n) return '0'
  if (n < 1) return `${Math.round(n * 1000)}m`
  return `${+n.toFixed(2)}`
}

export function pct(a: number, b: number): number {
  if (!b) return 0
  return Math.min(100, (a / b) * 100)
}

export function localTime(ts: string | undefined): string {
  if (!ts) return ''
  const d = new Date(ts)
  if (isNaN(d.getTime())) return ts
  return d.toLocaleString(undefined, {
    year: 'numeric',
    month: 'short',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
  })
}

export function plural(n: number, one: string, many = one + 's'): string {
  return `${n} ${n === 1 ? one : many}`
}

export function cellText(v: unknown): string {
  if (v === null || v === undefined) return ''
  if (typeof v === 'object') return JSON.stringify(v)
  return String(v)
}

// Printer columns of custom resources often come in capitals ("READY",
// "MESSAGE"). Show them in sentence case like the built-in columns, but
// keep short acronyms.
const ACRONYMS = new Set(['CIDR', 'CIDRS', 'FQDN', 'UUID', 'ARN', 'HTTP', 'HTTPS'])

export function columnLabel(n: string): string {
  if (/[a-z]/.test(n) || n.length <= 3 || ACRONYMS.has(n)) return n
  return n.charAt(0) + n.slice(1).toLowerCase()
}

// A LabelSelector object as the string form that the API accepts.
export function selectorString(sel: any): string {
  if (!sel) return ''
  const parts: string[] = []
  for (const [k, v] of Object.entries(sel.matchLabels ?? {})) parts.push(`${k}=${v}`)
  for (const e of sel.matchExpressions ?? []) {
    const vals = (e.values ?? []).join(',')
    if (e.operator === 'In') parts.push(`${e.key} in (${vals})`)
    else if (e.operator === 'NotIn') parts.push(`${e.key} notin (${vals})`)
    else if (e.operator === 'Exists') parts.push(e.key)
    else if (e.operator === 'DoesNotExist') parts.push(`!${e.key}`)
  }
  return parts.join(',')
}

export function decodeBase64(s: string): { text: string; binary: boolean; size: number } {
  try {
    const bin = atob(s)
    const bytesArr = Uint8Array.from(bin, (c) => c.charCodeAt(0))
    const text = new TextDecoder('utf-8', { fatal: true }).decode(bytesArr)
    return { text, binary: false, size: bytesArr.length }
  } catch {
    return { text: s, binary: true, size: Math.floor((s.length * 3) / 4) }
  }
}

// Kubernetes quantities such as 250m, 1.5Gi or 512Mi.
export function parseQuantity(q: string | number | undefined): number {
  if (q === undefined || q === null || q === '') return 0
  if (typeof q === 'number') return q
  const m = /^([0-9.]+)([a-zA-Z]*)$/.exec(q.trim())
  if (!m) return 0
  const v = parseFloat(m[1])
  const suf: Record<string, number> = {
    '': 1, m: 1e-3, u: 1e-6, n: 1e-9, k: 1e3, K: 1e3, M: 1e6, G: 1e9, T: 1e12, P: 1e15,
    Ki: 1024, Mi: 1024 ** 2, Gi: 1024 ** 3, Ti: 1024 ** 4, Pi: 1024 ** 5,
  }
  return v * (suf[m[2]] ?? 1)
}
