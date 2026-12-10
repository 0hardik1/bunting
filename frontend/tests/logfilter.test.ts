import assert from 'node:assert/strict'
import { test } from 'node:test'
import { LogFilter, compileFilter, matches } from '../src/lib/logfilter.ts'
import { noteLine, parseLine, type LogRecord } from '../src/lib/logparse.ts'

// A random generator with a seed, so that a failure can be repeated.
function rng(seed: number) {
  return () => {
    seed = (seed * 1664525 + 1013904223) >>> 0
    return seed / 4294967296
  }
}

const WORDS = ['alpha', 'Beta', 'gamma', 'delta', 'request', 'REQUEST', 'timeout', 'a.b', '(x)']
const LEVELS = ['info', 'warn', 'error', 'debug']

test('text is found without regard to letter case, and special characters are plain text', () => {
  const r = parseLine('app', 'GET /a.b?x=(1) Request done')
  assert.ok(matches(r, compileFilter('request', 'all')))
  assert.ok(matches(r, compileFilter('a.b?x=(1)', 'all')))
  assert.equal(matches(r, compileFilter('axb', 'all')), false)
  assert.ok(matches(r, compileFilter('/a.b\\?x/', 'all')))
  assert.ok(matches(r, compileFilter('/REQ.*done$/', 'all')))
  // An expression that is not correct is plain text.
  assert.equal(compileFilter('/(/', 'all').regex, false)
})

test('the level filter', () => {
  const warn = parseLine('app', '{"level":"warn","msg":"w"}')
  const err = parseLine('app', '{"level":"error","msg":"e"}')
  const info = parseLine('app', 'plain')
  assert.deepEqual([warn, err, info].map((r) => matches(r, compileFilter('', 'warn'))), [true, true, false])
  assert.deepEqual([warn, err, info].map((r) => matches(r, compileFilter('', 'error'))), [false, true, false])
})

test('a note is in the list only when there is no filter', () => {
  const n = noteLine('10 lines are not here')
  assert.ok(matches(n, compileFilter('', 'all')))
  assert.equal(matches(n, compileFilter('lines', 'all')), false)
  assert.equal(matches(n, compileFilter('', 'warn')), false)
})

test('with no filter, the result is the input', () => {
  const f = new LogFilter()
  const records = [parseLine('app', 'a'), parseLine('app', 'b')]
  assert.equal(f.apply(records, compileFilter('', 'all')), records)
})

test('the result of the incremental filter is the result of a filter of all records', () => {
  const rnd = rng(7)
  const pick = <T>(a: T[]) => a[Math.floor(rnd() * a.length)]
  const f = new LogFilter()
  let records: LogRecord[] = []
  let text = 'req'
  let level: 'all' | 'warn' | 'error' = 'all'
  let last: LogRecord[] | null = null
  for (let step = 0; step < 400; step++) {
    const what = rnd()
    if (what < 0.6) {
      // New lines at the end, and old lines go away at the start.
      const add = Array.from({ length: Math.floor(rnd() * 20) }, () => parseLine('app', JSON.stringify({ level: pick(LEVELS), msg: `${pick(WORDS)} ${pick(WORDS)} ${Math.floor(rnd() * 50)}` })))
      records = records.concat(add)
      if (records.length > 150) records = records.slice(records.length - 150)
    } else if (what < 0.7) records = []
    else if (what < 0.8) text += pick(['u', 'e', 's', 't', ' '])
    else if (what < 0.9) text = pick(['', 're', 'req', '/a.+a/', 'beta', '(x)', 'TIME'])
    else level = pick(['all', 'warn', 'error'])
    const spec = compileFilter(text, level)
    const got = f.apply(records, spec)
    const want = records.filter((r) => matches(r, spec))
    assert.deepEqual(got.map((r) => r.id), want.map((r) => r.id), `step ${step}, filter "${text}", level ${level}`)
    // Nothing new and the same filter: the same array, so the view does no work.
    if (what >= 0.6 && what < 0.7 && last && records.length === 0 && got.length === 0 && last.length === 0 && spec.re) assert.equal(got, last)
    last = got
  }
})

test('the same input and filter gives the same array', () => {
  const f = new LogFilter()
  const records = ['one request', 'two', 'three request'].map((t) => parseLine('app', t))
  const spec = compileFilter('request', 'all')
  const a = f.apply(records, spec)
  assert.equal(a.length, 2)
  assert.equal(f.apply(records, compileFilter('request', 'all')), a)
  // A new line that does not match changes nothing.
  assert.equal(f.apply(records.concat(parseLine('app', 'four')), spec), a)
})
