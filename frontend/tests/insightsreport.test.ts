import assert from 'node:assert/strict'
import { test } from 'node:test'
import {
  agoText,
  askText,
  checkState,
  codeParts,
  countFindings,
  countWords,
  filterFindings,
  hiddenObjects,
  markdownReport,
  mdBlock,
  mdCode,
  mdText,
  modelName,
  reportFileName,
  resolvedToday,
  skippedChecks,
  splitFindings,
  untilText,
} from '../src/lib/insightsreport.ts'
import type { Finding, InsightsReport, Pack, PackReport } from '../src/lib/types.ts'

const NOW = Date.parse('2026-12-23T20:30:00Z')
const at = (min: number) => new Date(NOW - min * 60_000).toISOString()

function finding(id: string, extra: Partial<Finding> = {}): Finding {
  return { id, check: 'c', pack: 'ops', severity: 'warning', title: id, detail: 'Detail.', objects: [], count: 0, firstSeen: at(60), ...extra }
}

function pack(p: Pack, extra: Partial<PackReport> = {}): PackReport {
  return { pack: p, enabled: true, intervalMin: 5, model: 'sonnet', lastRun: at(2), nextRun: at(-3), checks: 9, ...extra }
}

function report(extra: Partial<InsightsReport> = {}): InsightsReport {
  return { context: 'prod-eu', running: false, packs: [pack('ops')], findings: [], ai: false, usage: { known: false, fiveHour: 0, week: 0 }, ...extra }
}

const ids = (l: Finding[]) => l.map((f) => f.id)

test('findings are in the order severity, new, newest, title', () => {
  const list = [
    finding('info', { severity: 'info', new: true }),
    finding('b', { title: 'B' }),
    finding('a', { title: 'A' }),
    finding('newest', { firstSeen: at(1) }),
    finding('old but new to the user', { firstSeen: at(900), new: true }),
    finding('no date', { firstSeen: undefined }),
    finding('critical', { severity: 'critical', firstSeen: at(9000) }),
  ]
  const want = ['critical', 'old but new to the user', 'newest', 'a', 'b', 'no date', 'info']
  assert.deepEqual(ids(splitFindings(list, 'all').active), want)
  // The order does not depend on the order of the report.
  assert.deepEqual(ids(splitFindings([...list].reverse(), 'all').active), want)
})

test('findings go to the active, the snoozed and the resolved list of a tab', () => {
  const snooze = { severity: 'warning' as const, at: at(5) }
  const list = [
    finding('active'),
    finding('snoozed', { snooze }),
    // A snoozed problem that went away is resolved.
    finding('gone', { snooze, resolvedAt: at(50) }),
    finding('gone later', { resolvedAt: at(5) }),
    finding('other', { pack: 'security' }),
  ]
  const ops = splitFindings(list, 'ops')
  assert.deepEqual(ids(ops.active), ['active'])
  assert.deepEqual(ids(ops.snoozed), ['snoozed'])
  assert.deepEqual(ids(ops.resolved), ['gone later', 'gone'])
  assert.deepEqual(ids(splitFindings(list, 'all').active), ['active', 'other'])
  assert.deepEqual(splitFindings(null, 'all'), { active: [], snoozed: [], resolved: [] })
})

test('the filter looks in the title, the namespace and the object names', () => {
  const list = [
    finding('1', { title: 'Container api runs out of memory', namespace: 'shop', objects: [{ key: 'pods', kind: 'Pod', namespace: 'shop', name: 'api-7f9c' }] }),
    finding('2', { title: 'Volume is pending', namespace: 'tools', objects: null }),
  ]
  assert.equal(filterFindings(list, '  '), list)
  assert.deepEqual(ids(filterFindings(list, 'MEMORY')), ['1'])
  assert.deepEqual(ids(filterFindings(list, '7f9')), ['1'])
  assert.deepEqual(ids(filterFindings(list, 'shop/api')), ['1'])
  assert.deepEqual(ids(filterFindings(list, 'tools')), ['2'])
  // All words must match, in any order.
  assert.deepEqual(ids(filterFindings(list, 'memory shop')), ['1'])
  assert.deepEqual(ids(filterFindings(list, 'memory tools')), [])
})

test('the counts have only active findings', () => {
  const c = countFindings([
    finding('1', { severity: 'info' }),
    finding('2', { severity: 'critical', pack: 'security', new: true }),
    finding('3', { severity: 'critical', resolvedAt: at(1) }),
    finding('4', { severity: 'critical', snooze: { severity: 'critical', at: at(1) } }),
  ])
  assert.deepEqual([c.all.total, c.all.worst, c.all.fresh], [2, 'critical', 1])
  assert.deepEqual([c.ops.total, c.ops.worst], [1, 'info'])
  assert.deepEqual([c.capacity.total, c.capacity.worst], [0, null])
  assert.equal(countWords(c.all), '1 critical, 1 note')
  assert.equal(countWords(countFindings([finding('1'), finding('2')]).all), '2 warnings')
})

test('findings that went away in the last day', () => {
  assert.equal(resolvedToday([finding('1'), finding('2', { resolvedAt: at(60) }), finding('3', { resolvedAt: at(60 * 25) })], NOW), 1)
  assert.equal(resolvedToday(null, NOW), 0)
})

test('no findings is good news only when all checks ran', () => {
  const ok = checkState([pack('ops'), pack('security', { lastRun: at(30), nextRun: at(-1) })], 'all')
  assert.deepEqual([ok.kind, ok.checks, ok.lastRun, ok.nextRun, ok.gap], ['ok', 18, at(2), at(-1), ''])

  const never = pack('upgrade', { lastRun: undefined, checks: 0 })
  assert.equal(checkState([never], 'all').kind, 'waiting')
  assert.equal(checkState([], 'all').kind, 'waiting')
  assert.equal(checkState(null, 'ops').kind, 'waiting')

  const part = checkState([pack('ops', { error: 'timeout' }), pack('security', { skipped: [{ check: 'a', title: 'A', reason: 'no' }] }), never], 'all')
  assert.equal(part.kind, 'partial')
  assert.equal(part.gap, 'The last run of Ops failed. 1 check could not run. Upgrade did not run yet.')
  // The first run failed: this is not "did not run yet".
  assert.equal(checkState([pack('ops', { lastRun: undefined, checks: 0, error: 'timeout' })], 'ops').gap, 'The last run of Ops failed.')
  // A run without any check says nothing about the cluster.
  assert.equal(checkState([pack('ops', { checks: 0 })], 'ops').kind, 'partial')

  // A pack that is off is not a gap.
  assert.equal(checkState([pack('ops'), pack('security', { enabled: false, error: 'old' })], 'all').kind, 'ok')
  assert.equal(checkState([pack('ops', { enabled: false })], 'ops').kind, 'off')
})

test('skipped checks of the packs that are on', () => {
  const skipped = [{ check: 'rbac', title: 'Wide access', reason: 'Denied.' }]
  const packs = [pack('security', { skipped }), pack('upgrade', { skipped, enabled: false })]
  assert.deepEqual(skippedChecks(packs, 'all'), [{ pack: 'security', ...skipped[0] }])
  assert.deepEqual(skippedChecks(packs, 'ops'), [])
})

test('relative times', () => {
  assert.equal(agoText(at(0.5), NOW), 'just now')
  assert.equal(agoText(at(2), NOW), '2m ago')
  // The clock of the page has steps, so a time can be a little later.
  assert.equal(agoText(at(-0.1), NOW), 'just now')
  assert.equal(untilText(at(-3), NOW), 'in 3m')
  assert.equal(untilText(at(-0.5), NOW), 'in less than 1m')
  assert.equal(untilText(at(1), NOW), 'now')
})

test('model names', () => {
  assert.equal(modelName('sonnet'), 'Claude Sonnet')
  assert.equal(modelName('claude-family-1-2'), 'Claude Family 1.2')
  assert.equal(modelName('claude-family-1-2-20260131'), 'Claude Family 1.2')
  assert.equal(modelName('claude-family-3[1m]'), 'Claude Family 3')
  assert.equal(modelName('us.anthropic.claude-x:0'), 'us.anthropic.claude-x:0')
  assert.equal(modelName(''), '')
})

test('names in backticks become code', () => {
  assert.deepEqual(codeParts('Raise `api` now'), [
    { code: false, text: 'Raise ' },
    { code: true, text: 'api' },
    { code: false, text: ' now' },
  ])
  assert.deepEqual(codeParts('one ` only'), [{ code: false, text: 'one ` only' }])
  assert.deepEqual(codeParts('<b>'), [{ code: false, text: '<b>' }])
  assert.deepEqual(codeParts(''), [])
})

test('the text for the chat is short and has the facts', () => {
  const objects = Array.from({ length: 30 }, (_, i) => ({ key: 'pods', kind: 'Pod', namespace: 'shop', name: `api-${i}`, note: i ? undefined : 'container api' }))
  const t = askText(finding('x', { title: 'It crashes', namespace: 'shop', objects, count: 120, evidence: ['Exit code 137'] }))
  assert.match(t, /^Finding: It crashes\nSeverity: warning\. Pack: ops\. Check: c\.\nDetail\.\nNamespace: shop\n/)
  assert.match(t, /- Pod shop\/api-0 \(container api\)\n/)
  assert.match(t, /- Pod shop\/api-19\n- and 100 more\nEvidence:\n- Exit code 137$/)
  assert.doesNotMatch(t, /api-20/)
  assert.equal(hiddenObjects(finding('x', { objects, count: 120 })), 90)
  assert.equal(hiddenObjects(finding('x', { objects: null, count: 0 })), 0)
})

test('texts of the cluster cannot change the Markdown', () => {
  assert.equal(mdText('a | b\n# title\r\n- item'), 'a \\| b \\# title - item')
  assert.equal(mdText('- item'), '\\- item')
  assert.equal(mdText('1. item'), '1\\. item')
  assert.equal(mdText('**x** _y_ `z` <img src=x> [l](u)'), '\\*\\*x\\*\\* \\_y\\_ \\`z\\` \\<img src=x\\> \\[l\\](u)')
  assert.equal(mdText('![x](https://e.example/p.png)'), '!\\[x\\](https://e.example/p.png)')
  assert.equal(mdText('a &lt; b & c'), 'a \\&lt; b & c')
  assert.equal(mdText('C:\\'), 'C:\\\\')

  assert.equal(mdCode('api'), '`api`')
  assert.equal(mdCode('a`b'), '``a`b``')
  assert.equal(mdCode('`a``b'), '``` `a``b ```')
  assert.equal(mdCode('a\n\nb'), '`a b`')
  assert.equal(mdCode(' '), '')

  assert.equal(mdBlock('kubectl get pods\n', 'sh'), '```sh\nkubectl get pods\n```')
  assert.equal(mdBlock('a: |\n  ```\n  # x\n  ```', 'yaml'), '````yaml\na: |\n  ```\n  # x\n  ```\n````')
  assert.equal(mdBlock('x', 'sh`\n# y'), '```\nx\n```')
})

test('the report has all parts', () => {
  const r = report({
    packs: [
      pack('ops', {
        analysis: { headline: 'The shop is *down*', summary: '', groups: [], model: 'claude-family-1-2', at: at(3) },
        stale: true,
      }),
      pack('security', { skipped: [{ check: 'rbac', title: 'Wide access rights', reason: 'You cannot list roles.' }] }),
      pack('capacity', { enabled: false }),
      pack('upgrade', { error: 'dial tcp: i/o timeout' }),
    ],
    findings: [
      finding('oom', {
        severity: 'critical',
        title: 'Container api runs out of memory',
        namespace: 'shop',
        objects: [{ key: 'deployments.apps', kind: 'Deployment', namespace: 'shop', name: 'api', note: 'container api' }],
        count: 3,
        evidence: ['Exit code 137 | OOMKilled'],
        fixes: [{ label: 'Raise the limit', lang: 'sh', text: 'kubectl set resources deployment/api', changes: true, note: 'Check for a leak first.' }],
      }),
      finding('admin', { pack: 'security', title: 'ci is admin', snooze: { reason: 'Until\nJanuary', severity: 'warning', at: at(5) } }),
      finding('later', { title: 'Later', snooze: { until: at(-1440), severity: 'warning', at: at(5) } }),
      finding('gone', { title: 'Resolved problem', resolvedAt: at(5) }),
    ],
    stats: {
      version: 'v1.36.4', nodes: 6, nodesReady: 5, namespaces: 14, pods: 182, podsReady: 176, workloads: 74, workloadsReady: 72,
      cpuAllocatable: 90, cpuRequests: 45, cpuUsage: 9, memAllocatable: 100 * 1024 ** 3, memRequests: 73 * 1024 ** 3, memUsage: 0, metricsAvailable: true,
    },
  })
  const md = markdownReport(r, { name: 'Prod EU', production: true, at: NOW })
  const has = (s: string) => assert.ok(md.includes(s), `${s}\n\nis not in\n\n${md}`)
  has('# Insights report: Prod EU\n')
  has('- Time: 2026-12-23 20:30 UTC\n')
  has('- Context: `prod-eu` (production)\n')
  has('- Active findings: 1 (1 critical)\n')
  has('- Not complete: The last run of Upgrade failed. 1 check could not run.\n')
  has('| Nodes ready | 5 of 6 |\n')
  has('| CPU requests | 50% (45 of 90 cores) |\n')
  has('| Memory requests | 73% (73.0 GiB of 100 GiB) |\n')
  has('| CPU in use | 10% (9 cores) |\n')
  has('## Summary (AI text)\n')
  has('- **Ops**: The shop is \\*down\\* (Claude Family 1.2, 2026-12-23 20:27 UTC, the findings changed after this text)\n')
  has('## Ops (1)\n\n### Critical: Container api runs out of memory\n\nDetail.\n\nNamespace `shop`, first seen 2026-12-23 19:30 UTC.\n')
  has('**Objects (3)**\n\n- Deployment `shop/api` (container api)\n- and 2 more\n')
  has('- Exit code 137 \\| OOMKilled\n')
  has('**Fix: Raise the limit**\n\nThis changes the cluster. Read it before you run it.\n\nCheck for a leak first.\n\n```sh\nkubectl set resources deployment/api\n```\n')
  has('## Accepted risks\n\n- **ci is admin** (Security, warning): Until January\n')
  has('## Snoozed\n\n- **Later** (Ops, warning) until 2026-12-24 20:30 UTC: no reason given\n')
  has('- **All Upgrade checks**: dial tcp: i/o timeout\n')
  has('- **Wide access rights** (Security): You cannot list roles.\n')
  has('- **All Capacity checks**: off in the settings\n')
  assert.ok(!md.includes('Resolved problem'))
  assert.doesNotMatch(md, /\n\n\n|undefined|NaN|\u2014/)
})

test('a report without findings does not claim more than the checks know', () => {
  const opts = { name: 'x', production: false, at: NOW }
  assert.match(markdownReport(report(), opts), /## Findings\n\nNo active findings\.\n/)
  const never = markdownReport(report({ packs: [pack('ops', { lastRun: undefined, checks: 0 })] }), opts)
  assert.match(never, /- Last checks: did not run yet\n/)
  assert.match(never, /No active findings, but the checks are not complete\.\n/)
  // The backend can send null for an empty list.
  assert.match(markdownReport({ ...report(), packs: null as any, findings: null as any }, opts), /did not run yet/)
})

test('the file name is safe', () => {
  const d = new Date(2026, 0, 5, 23, 59).getTime()
  assert.equal(reportFileName('prod-eu', d), 'insights-prod-eu-2026-01-05.md')
  assert.equal(reportFileName('arn:aws:eks:eu-west-1:1:cluster/shop', d), 'insights-arn-aws-eks-eu-west-1-1-cluster-shop-2026-01-05.md')
  assert.equal(reportFileName('../../x', d), 'insights-x-2026-01-05.md')
  assert.equal(reportFileName('///', d), 'insights-cluster-2026-01-05.md')
})

test('the Apps pack with no namespace is not a gap in the result', () => {
  const apps = pack('apps', { enabled: false, setup: true, lastRun: undefined, checks: 0 })
  assert.equal(checkState([pack('ops'), apps], 'all').kind, 'ok')
  assert.equal(checkState([pack('ops'), apps], 'apps').kind, 'off')
  const text = markdownReport(report({ packs: [pack('ops'), apps] }), { name: 'x', production: false, at: Date.parse('2026-12-23T10:00:00Z') })
  assert.match(text, /\*\*All Apps checks\*\*: no namespace is selected/)
})
