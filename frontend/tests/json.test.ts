import assert from 'node:assert/strict'
import { test } from 'node:test'
import { countRows, embeddedJson } from '../src/lib/json.ts'

test('a text that holds a JSON document is read as that document', () => {
  const body = { kind: 'AdmissionReview', request: { uid: 'b7ac', object: { kind: 'CronJob' } } }
  assert.deepEqual(embeddedJson(JSON.stringify(body)), body)
  assert.deepEqual(embeddedJson('[1,"two",{"three":3}]'), [1, 'two', { three: 3 }])
})

test('a document with space or a line break around it is read', () => {
  // The Go JSON encoder ends each document with a line break. A request
  // body in a log line thus ends with one.
  assert.deepEqual(embeddedJson('{"a":1}\n'), { a: 1 })
  assert.deepEqual(embeddedJson(' \t{"a":1}\r\n'), { a: 1 })
})

test('a text that only looks like JSON stays a text', () => {
  for (const s of [
    '{not json}',
    '[INFO] started [ok]',
    '{"kind":"AdmissionReview","request":{"uid":"b7', // a cut body
    '{"a":1} and more',
    'plain text',
    '"{\\"a\\":1}"',
    '42',
    'null',
    '',
    '{',
  ]) {
    assert.equal(embeddedJson(s), undefined, s)
  }
})

test('an empty document stays a text', () => {
  assert.equal(embeddedJson('{}'), undefined)
  assert.equal(embeddedJson('[]'), undefined)
  assert.equal(embeddedJson(' { } '), undefined)
})

test('a long integer in an embedded document keeps its digits', () => {
  const v = embeddedJson('{"id":1234567890123456789}') as { id: unknown }
  assert.equal(String(v.id), '1234567890123456789')
})

test('the row count includes the documents in texts', () => {
  const inner = { a: 1, b: [1, 2, 3], c: { d: 'x' } }
  // inner has 8 rows: the document, a, b, three items, c and d.
  assert.equal(countRows(inner, 1000, 100), 8)
  const line = { msg: 'Received request.', req_body: JSON.stringify(inner) + '\n' }
  assert.equal(countRows(line, 1000, 100), 1 + 1 + 8)
  // A document in a text of a document in a text.
  const outer = { body: JSON.stringify({ annotation: JSON.stringify(inner) }) }
  assert.equal(countRows(outer, 1000, 100), 1 + 1 + 8)
  // A text that is not a document is one row.
  assert.equal(countRows({ body: '{not json}' }, 1000, 100), 2)
})

test('the row count of a large embedded document stops at the limit', () => {
  const items = Array.from({ length: 5000 }, (_, i) => ({ name: 'item-' + i, value: i }))
  const line = { req_body: JSON.stringify({ items }) }
  assert.equal(countRows(line, 4000, 100) < 4000, true)
  assert.equal(countRows(line, 4000, 10_000), 4000)
})
