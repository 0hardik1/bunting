import assert from 'node:assert/strict'
import { test } from 'node:test'
import { parseJson, toJson } from '../src/lib/json.ts'
import { ansiToHtml, canOpen, lineText, lineValue, parseLine, OPEN_TEXT_CHARS } from '../src/lib/logparse.ts'

const TS = '2026-12-09T20:00:00.123456789Z'

test('a JSON line has a short summary', () => {
  const doc = { level: 'error', ts: 1, msg: 'request failed', a: 1, b: 'two', c: [1, 2, 3], d: { x: 1 }, e: null, f: true, g: 'x'.repeat(500), h: 8, i: 9, error: 'boom' }
  const r = parseLine('app', `${TS} ${JSON.stringify(doc)}`)
  assert.equal(r.format, 'json')
  assert.equal(r.level, 'error')
  assert.equal(r.msg, 'request failed')
  assert.equal(r.tsText, TS)
  assert.equal(r.ts, Date.parse(TS))
  // The error comes first. Lists and objects are not written out.
  assert.deepEqual(r.fields.slice(0, 5), [['error', 'boom'], ['a', '1'], ['b', 'two'], ['c', '[3]'], ['d', '{…}']])
  assert.ok(r.fields.length <= 6)
  assert.equal(r.count, 10)
  assert.equal(r.rest, r.count - r.fields.length)
  assert.ok(canOpen(r))
  // The record does not keep the document: it is parsed again on demand.
  assert.deepEqual(lineValue(r), doc)
  assert.equal('json' in r, false)
})

test('the summary of a JSON line with many long fields stays small', () => {
  const doc: Record<string, string> = { msg: 'm' }
  for (let i = 0; i < 80; i++) doc['key' + i] = 'v'.repeat(300)
  const r = parseLine('app', JSON.stringify(doc))
  const chars = r.fields.reduce((n, [k, v]) => n + k.length + v.length, 0)
  assert.ok(chars < 600, `summary has ${chars} characters`)
  assert.equal(r.count, 80)
  assert.equal(r.rest, 80 - r.fields.length)
})

test('a large JSON line is not parsed when it comes in', () => {
  const doc = { level: 'warn', msg: 'big "quoted" message', items: Array.from({ length: 3000 }, (_, i) => ({ id: i, name: 'item ' + i })) }
  const line = JSON.stringify(doc)
  assert.ok(line.length > 32768)
  const r = parseLine('app', line)
  assert.equal(r.format, 'json')
  assert.equal(r.level, 'warn')
  assert.equal(r.msg, 'big "quoted" message')
  assert.equal(r.rest, -1)
  assert.deepEqual(r.fields, [])
  assert.ok(canOpen(r))
  assert.deepEqual(lineValue(r), doc)
})

test('a line that the backend cut is not a broken record', () => {
  const head = '{"level":"error","msg":"dump","data":"'
  const r = parseLine('app', `${TS} ${head}${'A'.repeat(100000)}`, true)
  assert.equal(r.cut, true)
  assert.equal(r.level, 'error')
  assert.equal(r.msg, 'dump')
  assert.equal(lineValue(r), null)
  assert.equal(lineText(r).length, Math.min(OPEN_TEXT_CHARS, r.text.length))
})

test('a long plain line shows only its start', () => {
  const r = parseLine('app', 'ERROR ' + 'word '.repeat(5000))
  assert.equal(r.format, 'text')
  assert.equal(r.level, 'error')
  assert.equal(r.msg.length, 2000)
  assert.equal(r.more, r.text.length - 2000)
  assert.ok(canOpen(r))
})

test('a short plain line cannot be opened', () => {
  const r = parseLine('app', `${TS} [INFO] connection established`)
  assert.equal(r.level, 'info')
  assert.equal(r.msg, '[INFO] connection established')
  assert.equal(canOpen(r), false)
})

test('a message with line breaks counts the breaks', () => {
  const r = parseLine('app', JSON.stringify({ level: 'error', msg: 'a\nb\nc' }))
  assert.equal(r.breaks, 2)
})

test('klog, logfmt, console and HTTP lines', () => {
  const k = parseLine('app', 'I1209 21:10:01.123456       1 reflector.go:100] "Watch closed" type="*v1.Pod" resourceVersion="12"')
  assert.equal(k.format, 'klog')
  assert.equal(k.level, 'info')
  assert.equal(k.msg, 'Watch closed')
  assert.deepEqual(k.fields, [['caller', 'reflector.go:100'], ['type', '*v1.Pod'], ['resourceVersion', '12']])
  assert.deepEqual(lineValue(k), { message: 'Watch closed', caller: 'reflector.go:100', type: '*v1.Pod', resourceVersion: '12' })

  const l = parseLine('app', 'time=2026-12-09T20:00:00Z level=warn msg="cache miss" key=user:42 ttl=30s')
  assert.equal(l.format, 'logfmt')
  assert.equal(l.level, 'warn')
  assert.equal(l.msg, 'cache miss')
  assert.deepEqual(l.fields, [['key', 'user:42'], ['ttl', '30s']])

  // The first time is from the kubelet, the second is from the program.
  const c = parseLine('app', `${TS} 2026-12-09T20:00:00Z ERR server.go:12 > request failed status=500`)
  assert.equal(c.format, 'console')
  assert.equal(c.level, 'error')
  assert.equal(c.msg, 'request failed')
  assert.deepEqual(c.fields, [['caller', 'server.go:12'], ['status', '500']])

  const h = parseLine('app', '10.0.0.1 - - [09/Dec/2026:20:00:00 +0000] "GET /healthz HTTP/1.1" 503 12 "-" "kube-probe/1.34"')
  assert.equal(h.format, 'http')
  assert.equal(h.httpStatus, 503)
  assert.equal(h.level, 'error')
})

test('color codes are not in the text that the filter reads', () => {
  const r = parseLine('app', '\x1b[32mINFO\x1b[0m server started')
  assert.equal(r.text, 'INFO server started')
  assert.notEqual(r.raw, r.text)
  const plain = parseLine('app', 'no colors')
  // No copy of the line when it has no codes.
  assert.equal(plain.raw, plain.text)
})

test('ansiToHtml escapes HTML and does not cut in a color code', () => {
  assert.equal(ansiToHtml('<b>&"'), '&lt;b&gt;&amp;&quot;')
  const html = ansiToHtml('\x1b[31mred<i>\x1b[0m')
  assert.equal(html, '<span style="color:#f26065;">red&lt;i&gt;</span>')
  const cut = ansiToHtml('abc\x1b[31mdef', 6)
  assert.equal(cut, 'abc')
})

test('ids of records go up', () => {
  const a = parseLine('app', 'one')
  const b = parseLine('app', 'two')
  assert.ok(b.id > a.id)
})

test('parseJson keeps the digits of a long integer', (t) => {
  let source = false
  JSON.parse('1', function (_k, v, ctx?: { source?: string }) {
    source = typeof ctx?.source === 'string'
    return v
  } as (k: string, v: unknown) => unknown)
  const v = parseJson('{"id":12345678901234567890,"n":12,"f":1.5,"s":"1234567890123456789012"}') as Record<string, unknown>
  assert.equal(v.n, 12)
  assert.equal(v.f, 1.5)
  assert.equal(v.s, '1234567890123456789012')
  if (!source) {
    t.diagnostic('this engine does not give the source text of a JSON value')
    return
  }
  assert.equal(String(v.id), '12345678901234567890')
  assert.equal(JSON.stringify(JSON.parse(toJson(v).replace('12345678901234567890', '1'))), '{"id":1,"n":12,"f":1.5,"s":"1234567890123456789012"}')
  assert.ok(toJson(v).includes('12345678901234567890'))
})

test('a compact row shows all digits of a long integer', () => {
  const r = parseLine('c', '2026-12-09T10:00:00.000000000Z {"level":"info","msg":"done","span":1234567890123456789,"n":42,"big":-98765432109876543210}')
  const f = Object.fromEntries(r.fields)
  assert.equal(f.span, '1234567890123456789')
  assert.equal(f.n, '42')
  assert.equal(f.big, '-98765432109876543210')
})
