// Classifies table cells so that the UI can color them.
export type Tone = 'ok' | 'warn' | 'err' | 'muted' | ''

const OK = new Set([
  'running', 'ready', 'active', 'bound', 'available', 'succeeded', 'completed', 'complete',
  'true', 'established', 'healthy', 'normal', 'deployed', 'approved,issued', 'issued',
])
const WARN = new Set([
  'pending', 'containercreating', 'podinitializing', 'terminating', 'unknown', 'warning',
  'notready', 'released', 'progressing', 'scheduling', 'suspended', 'waiting', 'init',
])
const ERR = new Set([
  'crashloopbackoff', 'error', 'failed', 'imagepullbackoff', 'errimagepull', 'oomkilled',
  'evicted', 'createcontainerconfigerror', 'createcontainererror', 'invalidimagename',
  'lost', 'false', 'backoff', 'failedscheduling', 'unhealthy', 'containerstatusunknown',
  'runcontainererror', 'deadlineexceeded', 'nodelost', 'unschedulable',
])

const STATUS_COLUMNS = new Set(['status', 'phase', 'state', 'type', 'reason', 'ready', 'available', 'synced', 'health'])

// A finished pod (Completed, Succeeded) has no ready containers by design.
// Only rows with a Ready column are affected: a finished Job stays green.
const DONE = new Set(['completed', 'succeeded'])

export function isDone(columns: { name: string }[], cells: unknown[]): boolean {
  if (!columns.some((c) => c.name.toLowerCase() === 'ready')) return false
  const i = columns.findIndex((c) => c.name.toLowerCase() === 'status')
  return i >= 0 && DONE.has(String(cells[i] ?? '').trim().toLowerCase())
}

export function toneFor(column: string, value: unknown, done = false): Tone {
  const col = column.toLowerCase()
  const v = String(value ?? '').trim()
  if (!v) return ''
  if (v === '<none>' || v === '<unknown>' || v === '<pending>') return 'muted'
  if (done && col === 'ready') return 'muted'
  if (col === 'ready' || col === 'available' || col === 'up-to-date') {
    const m = /^(\d+)\/(\d+)$/.exec(v)
    if (m) {
      const a = +m[1]
      const b = +m[2]
      if (b === 0) return 'muted'
      return a === b ? 'ok' : a === 0 ? 'err' : 'warn'
    }
  }
  if (col === 'restarts') {
    // kubectl prints "34 (2d10h ago)". Old restarts are history, not a problem now:
    // only a restart in the last hour gets a color.
    const n = parseInt(v, 10)
    if (!(n > 0)) return ''
    const ago = /\(([^)]*) ago\)/.exec(v)?.[1]
    if (ago === undefined) return 'warn'
    return /[dhy]/.test(ago) ? 'muted' : 'warn'
  }
  if (!STATUS_COLUMNS.has(col)) return ''
  const key = v.toLowerCase().replace(/\s+/g, '')
  const first = key.split(/[,(]/)[0]
  if (ERR.has(first) || first.startsWith('init:error') || first.startsWith('init:crash')) return 'err'
  if (WARN.has(first) || first.startsWith('init:')) return 'warn'
  if (OK.has(first)) return 'ok'
  if (col === 'status' && first.includes('schedulingdisabled')) return 'warn'
  return ''
}

// Health of a whole row, used for the dot in the first column.
export function rowTone(columns: { name: string }[], cells: unknown[]): Tone {
  if (isDone(columns, cells)) return 'muted'
  let tone: Tone = ''
  for (let i = 0; i < columns.length; i++) {
    const t = toneFor(columns[i].name, cells[i])
    if (t === 'err') return 'err'
    if (t === 'warn') tone = 'warn'
    else if (t === 'ok' && !tone) tone = 'ok'
  }
  return tone
}
