// The logic of the Insights page that needs no browser: the sort, the
// filter, the counts, the words for the state of the checks, and the report
// for a handoff.
import { bytes, cores, duration, plural } from './format.ts'
import type { Finding, InsightsReport, Pack, PackReport, Severity } from './types'

// The tab of the page: one pack, or all packs.
export type Scope = Pack | 'all'

export const SEVERITIES: Severity[] = ['critical', 'warning', 'info']
export const SEVERITY_LABELS: Record<Severity, string> = { critical: 'Critical', warning: 'Warning', info: 'Note' }
const PACK_LABELS: Record<Pack, string> = { ops: 'Ops', apps: 'Apps', security: 'Security', capacity: 'Capacity', upgrade: 'Upgrade' }

export function packLabel(pack: string): string {
  return PACK_LABELS[pack as Pack] ?? pack
}

// A severity that this version does not know sorts last.
function rank(s: Severity): number {
  const i = SEVERITIES.indexOf(s)
  return i < 0 ? SEVERITIES.length : i
}

function time(ts: string | undefined): number {
  const t = ts ? Date.parse(ts) : NaN
  return isNaN(t) ? 0 : t
}

// ---- lists ----

// The active findings: severity, then new findings, then the newest, then
// the title. The ID is last, so that the order never changes between two
// reports with the same findings.
export function compareFindings(a: Finding, b: Finding): number {
  return (
    rank(a.severity) - rank(b.severity) ||
    Number(!!b.new) - Number(!!a.new) ||
    time(b.firstSeen) - time(a.firstSeen) ||
    a.title.localeCompare(b.title) ||
    (a.id < b.id ? -1 : a.id > b.id ? 1 : 0)
  )
}

export interface Lists {
  active: Finding[]
  snoozed: Finding[]
  resolved: Finding[]
}

// The findings of a tab in three sorted lists.
export function splitFindings(findings: Finding[] | null | undefined, scope: Scope): Lists {
  const l: Lists = { active: [], snoozed: [], resolved: [] }
  for (const f of findings ?? []) {
    if (scope !== 'all' && f.pack !== scope) continue
    if (f.resolvedAt) l.resolved.push(f)
    else if (f.snooze) l.snoozed.push(f)
    else l.active.push(f)
  }
  l.active.sort(compareFindings)
  l.snoozed.sort(compareFindings)
  l.resolved.sort((a, b) => time(b.resolvedAt) - time(a.resolvedAt) || compareFindings(a, b))
  return l
}

// A finding matches when each word of the query is in its title, its
// namespace or the names of its objects.
export function filterFindings(list: Finding[], query: string): Finding[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean)
  if (!words.length) return list
  return list.filter((f) => {
    let text = `${f.title}\n${f.namespace ?? ''}`
    for (const o of f.objects ?? []) text += `\n${o.namespace ? `${o.namespace}/` : ''}${o.name}`
    text = text.toLowerCase()
    return words.every((w) => text.includes(w))
  })
}

export interface Count {
  total: number
  worst: Severity | null
  fresh: number
  by: Record<Severity, number>
}

function emptyCount(): Count {
  return { total: 0, worst: null, fresh: 0, by: { critical: 0, warning: 0, info: 0 } }
}

// The active findings of each tab.
export function countFindings(findings: Finding[] | null | undefined): Record<Scope, Count> {
  const c: Record<Scope, Count> = { all: emptyCount(), ops: emptyCount(), apps: emptyCount(), security: emptyCount(), capacity: emptyCount(), upgrade: emptyCount() }
  for (const f of findings ?? []) {
    if (f.resolvedAt || f.snooze) continue
    for (const n of [c.all, c[f.pack]]) {
      if (!n) continue
      n.total++
      if (f.new) n.fresh++
      n.by[f.severity]++
      if (!n.worst || rank(f.severity) < rank(n.worst)) n.worst = f.severity
    }
  }
  return c
}

// Findings that went away in the last day. With the new ones, they tell what
// changed in the cluster.
export function resolvedToday(findings: Finding[] | null | undefined, now: number): number {
  return (findings ?? []).filter((f) => f.resolvedAt && now - time(f.resolvedAt) < 24 * 3600_000).length
}

export function scopePacks(packs: PackReport[] | null | undefined, scope: Scope): PackReport[] {
  return (packs ?? []).filter((p) => scope === 'all' || p.pack === scope)
}

export interface Skipped {
  pack: Pack
  check: string
  title: string
  reason: string
}

export function skippedChecks(packs: PackReport[] | null | undefined, scope: Scope): Skipped[] {
  return scopePacks(packs, scope)
    .filter((p) => p.enabled)
    .flatMap((p) => (p.skipped ?? []).map((s) => ({ pack: p.pack, ...s })))
}

// ---- words ----

// "2m ago". Seconds change too fast to be useful, so they are "just now".
export function agoText(ts: string | undefined, now: number): string {
  const sec = (now - time(ts)) / 1000
  return sec < 60 ? 'just now' : `${duration(sec)} ago`
}

export function untilText(ts: string | undefined, now: number): string {
  const sec = (time(ts) - now) / 1000
  return sec <= 0 ? 'now' : sec < 60 ? 'in less than 1m' : `in ${duration(sec)}`
}

export function andList(words: string[]): string {
  return words.length < 2 ? (words[0] ?? '') : `${words.slice(0, -1).join(', ')} and ${words[words.length - 1]}`
}

// "2 critical, 3 warnings, 1 note", without the parts that are zero.
export function countWords(c: Count): string {
  const parts: string[] = []
  if (c.by.critical) parts.push(`${c.by.critical} critical`)
  if (c.by.warning) parts.push(plural(c.by.warning, 'warning'))
  if (c.by.info) parts.push(plural(c.by.info, 'note'))
  return parts.join(', ')
}

export interface CheckState {
  // ok: all checks ran and found nothing. Only this state can look like a
  // success. partial: something did not run. waiting: nothing ran yet.
  // off: the packs are off.
  kind: 'ok' | 'partial' | 'waiting' | 'off'
  // The number of checks that ran, and the last time.
  checks: number
  lastRun: string
  nextRun: string
  // A sentence for the parts that did not run, or an empty text.
  gap: string
}

// What the checks of a tab can say. "No findings" is good news only when
// all checks of the tab ran.
export function checkState(packs: PackReport[] | null | undefined, scope: Scope): CheckState {
  const on = scopePacks(packs, scope).filter((p) => p.enabled)
  const ran = on.filter((p) => p.lastRun)
  const s: CheckState = { kind: 'ok', checks: 0, lastRun: '', nextRun: '', gap: '' }
  for (const p of ran) {
    s.checks += p.checks
    if (time(p.lastRun) > time(s.lastRun)) s.lastRun = p.lastRun!
  }
  for (const p of on) if (p.nextRun && (!s.nextRun || time(p.nextRun) < time(s.nextRun))) s.nextRun = p.nextRun
  if (!on.length) {
    s.kind = packs?.length ? 'off' : 'waiting'
    return s
  }
  const gaps: string[] = []
  const failed = on.filter((p) => p.error)
  const never = on.filter((p) => !p.lastRun && !p.error)
  const skipped = on.reduce((n, p) => n + (p.skipped?.length ?? 0), 0)
  if (failed.length) gaps.push(`The last run of ${andList(failed.map((p) => packLabel(p.pack)))} failed.`)
  if (skipped) gaps.push(`${plural(skipped, 'check')} could not run.`)
  if (!ran.length && !failed.length) {
    s.kind = 'waiting'
    return s
  }
  if (never.length) gaps.push(`${andList(never.map((p) => packLabel(p.pack)))} did not run yet.`)
  s.gap = gaps.join(' ')
  if (gaps.length || !s.checks) s.kind = 'partial'
  return s
}

// "claude-family-1-2" and "claude-family-1-2-20260131" as people write them.
// The settings can also have only the family ("sonnet").
export function modelName(id: string): string {
  const m = /^(?:claude-)?([a-z]+)((?:-\d{1,2})*)(?:-\d{8})?(?:\[.*\])?$/.exec(id)
  if (!m) return id
  const version = m[2].slice(1).replace(/-/g, '.')
  return `Claude ${m[1][0].toUpperCase()}${m[1].slice(1)}${version ? ` ${version}` : ''}`
}

// AI text and check texts can have names in backticks. Split them, so that
// the page can show them as code without any HTML from the text.
export function codeParts(text: string): { code: boolean; text: string }[] {
  return text
    .split(/(`[^`\n]+`)/)
    .filter(Boolean)
    .map((t) => (t.length > 2 && t.startsWith('`') && t.endsWith('`') ? { code: true, text: t.slice(1, -1) } : { code: false, text: t }))
}

// How many objects are not in the list of a finding: the backend sends only
// the first ones.
export function hiddenObjects(f: Finding): number {
  return Math.max(0, f.count - (f.objects?.length ?? 0))
}

function objectText(o: { kind: string; namespace?: string; name: string; note?: string }): string {
  return `${o.kind} ${o.namespace ? `${o.namespace}/` : ''}${o.name}${o.note ? ` (${o.note})` : ''}`
}

// The finding as a short text, for a question in the chat.
export function askText(f: Finding): string {
  const lines = [`Finding: ${f.title}`, `Severity: ${f.severity}. Pack: ${f.pack}. Check: ${f.check}.`, f.detail]
  if (f.namespace) lines.push(`Namespace: ${f.namespace}`)
  if (f.firstSeen) lines.push(`First seen: ${f.firstSeen}`)
  const objects = (f.objects ?? []).slice(0, 20)
  if (objects.length) {
    lines.push('Objects:', ...objects.map((o) => `- ${objectText(o)}`))
    if (f.count > objects.length) lines.push(`- and ${f.count - objects.length} more`)
  }
  if (f.evidence?.length) lines.push('Evidence:', ...f.evidence.map((e) => `- ${e}`))
  return lines.filter(Boolean).join('\n')
}

// ---- Markdown report ----

// Names and messages come from the cluster, and anyone who can create an
// object can write them. They must not change the structure of the report:
// a line break could start a heading, and a pipe could start a table cell.
export function mdText(s: string): string {
  return s
    .replace(/\s+/g, ' ')
    .trim()
    .replace(/[\\`*_[\]<>|~#]/g, '\\$&')
    .replace(/&(?=\w+;)/g, '\\&')
    .replace(/^([-+=])/, '\\$1')
    .replace(/^(\d+)([.)])/, '$1\\$2')
}

function longestRun(s: string): number {
  return Math.max(0, ...(s.match(/`+/g) ?? []).map((r) => r.length))
}

// A code span. Its fence is longer than all backticks in the text.
export function mdCode(s: string): string {
  const t = s.replace(/\s+/g, ' ').trim()
  if (!t) return ''
  const fence = '`'.repeat(longestRun(t) + 1)
  const pad = t.startsWith('`') || t.endsWith('`') ? ' ' : ''
  return fence + pad + t + pad + fence
}

export function mdBlock(text: string, lang: string): string {
  const fence = '`'.repeat(Math.max(3, longestRun(text) + 1))
  return `${fence}${/^[a-z]+$/.test(lang) ? lang : ''}\n${text.replace(/\r\n?/g, '\n').replace(/\n+$/, '')}\n${fence}`
}

// The report goes to people in other time zones, so its times are in UTC.
function utc(ts: string | number | undefined): string {
  const d = new Date(ts ?? NaN)
  return isNaN(d.getTime()) ? '' : `${d.toISOString().slice(0, 16).replace('T', ' ')} UTC`
}

function percent(a: number, b: number): string {
  return b ? `${Math.round((a / b) * 100)}%` : '0%'
}


function objectLines(f: Finding): string[] {
  const l = (f.objects ?? []).map((o) => `- ${mdText(o.kind)} ${mdCode(`${o.namespace ? `${o.namespace}/` : ''}${o.name}`)}${o.note ? ` (${mdText(o.note)})` : ''}`)
  const more = hiddenObjects(f)
  if (more) l.push(`- and ${more} more`)
  return l
}

function findingSection(f: Finding): string[] {
  const out = [`### ${SEVERITY_LABELS[f.severity] ?? mdText(f.severity)}: ${mdText(f.title)}`, '', mdText(f.detail), '']
  const facts = [f.namespace ? `Namespace ${mdCode(f.namespace)}` : '', f.firstSeen ? `first seen ${utc(f.firstSeen)}` : ''].filter(Boolean)
  if (facts.length) out.push(`${facts.join(', ').replace(/^f/, 'F')}.`, '')
  const objects = objectLines(f)
  if (objects.length) out.push(`**Objects (${Math.max(f.count, objects.length)})**`, '', ...objects, '')
  if (f.evidence?.length) out.push('**Evidence**', '', ...f.evidence.map((e) => `- ${mdText(e)}`), '')
  for (const x of f.fixes ?? []) {
    out.push(`**Fix: ${mdText(x.label)}**`, '')
    if (x.changes) out.push('This changes the cluster. Read it before you run it.', '')
    if (x.note) out.push(mdText(x.note), '')
    out.push(mdBlock(x.text, x.lang), '')
  }
  return out
}

export function markdownReport(r: InsightsReport, opts: { name: string; production: boolean; at: number }): string {
  const all = splitFindings(r.findings, 'all')
  const count = countFindings(r.findings).all
  const state = checkState(r.packs, 'all')
  const out: string[] = [`# Insights report: ${mdText(opts.name)}`, '']
  out.push(`- Time: ${utc(opts.at)}`)
  out.push(`- Context: ${mdCode(r.context)}${opts.production ? ' (production)' : ''}`)
  if (r.stats?.version) out.push(`- Kubernetes: ${mdText(r.stats.version)}`)
  out.push(`- Last checks: ${state.lastRun ? utc(state.lastRun) : 'did not run yet'}`)
  out.push(`- Active findings: ${count.total ? `${count.total} (${countWords(count)})` : 'none'}`)
  if (state.gap) out.push(`- Not complete: ${state.gap}`)
  if (r.paused) out.push(`- The checks are paused: ${mdText(r.paused)}`)
  out.push('')

  const s = r.stats
  if (s) {
    out.push('## Cluster', '', '| | |', '| --- | --- |')
    out.push(`| Nodes ready | ${s.nodesReady} of ${s.nodes} |`)
    out.push(`| Pods ready | ${s.podsReady} of ${s.pods} |`)
    out.push(`| Workloads ready | ${s.workloadsReady} of ${s.workloads} |`)
    out.push(`| CPU requests | ${percent(s.cpuRequests, s.cpuAllocatable)} (${cores(s.cpuRequests)} of ${cores(s.cpuAllocatable)} cores) |`)
    out.push(`| Memory requests | ${percent(s.memRequests, s.memAllocatable)} (${bytes(s.memRequests)} of ${bytes(s.memAllocatable)}) |`)
    if (s.metricsAvailable) {
      out.push(`| CPU in use | ${percent(s.cpuUsage, s.cpuAllocatable)} (${cores(s.cpuUsage)} cores) |`)
      out.push(`| Memory in use | ${percent(s.memUsage, s.memAllocatable)} (${bytes(s.memUsage)}) |`)
    }
    out.push('')
  }

  const written = (r.packs ?? []).filter((p) => p.enabled && p.analysis?.headline)
  if (written.length) {
    out.push('## Summary (AI text)', '', 'An AI model wrote these lines from the findings. Check them before you use them.', '')
    for (const p of written) {
      const a = p.analysis!
      out.push(`- **${packLabel(p.pack)}**: ${mdText(a.headline)} (${mdText(modelName(a.model))}, ${utc(a.at)}${p.stale ? ', the findings changed after this text' : ''})`)
    }
    out.push('')
  }

  if (!all.active.length) out.push('## Findings', '', state.kind === 'ok' ? 'No active findings.' : 'No active findings, but the checks are not complete.', '')
  for (const pack of Object.keys(PACK_LABELS) as Pack[]) {
    const list = all.active.filter((f) => f.pack === pack)
    if (list.length) out.push(`## ${packLabel(pack)} (${list.length})`, '', ...list.flatMap(findingSection))
  }

  const accepted = all.snoozed.filter((f) => !f.snooze!.until)
  const later = all.snoozed.filter((f) => f.snooze!.until)
  const line = (f: Finding, end: string) => `- **${mdText(f.title)}** (${packLabel(f.pack)}, ${f.severity})${end}: ${mdText(f.snooze!.reason || 'no reason given')}`
  if (accepted.length) out.push('## Accepted risks', '', ...accepted.map((f) => line(f, '')), '')
  if (later.length) out.push('## Snoozed', '', ...later.map((f) => line(f, ` until ${utc(f.snooze!.until)}`)), '')

  const skipped = skippedChecks(r.packs, 'all')
  const failed = (r.packs ?? []).filter((p) => p.enabled && p.error)
  const off = (r.packs ?? []).filter((p) => !p.enabled)
  if (skipped.length || failed.length || off.length) {
    out.push('## Checks that did not run', '')
    for (const p of failed) out.push(`- **All ${packLabel(p.pack)} checks**: ${mdText(p.error!)}`)
    for (const c of skipped) out.push(`- **${mdText(c.title)}** (${packLabel(c.pack)}): ${mdText(c.reason)}`)
    for (const p of off) out.push(`- **All ${packLabel(p.pack)} checks**: ${p.setup ? 'no namespace is selected' : 'off in the settings'}`)
    out.push('')
  }
  out.push('Bunting made this report. It only reads from the cluster.', '')
  return out.join('\n')
}

// A context name can be an ARN or a URL, so it is made safe for a file. The
// date is the local one: the file is for the person who saves it.
export function reportFileName(name: string, at: number): string {
  const safe = name.replace(/[^\w.-]+/g, '-').replace(/^[-.]+|[-.]+$/g, '').slice(0, 80) || 'cluster'
  const d = new Date(at)
  const two = (n: number) => String(n).padStart(2, '0')
  return `insights-${safe}-${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())}.md`
}
