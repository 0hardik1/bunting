import assert from 'node:assert/strict'
import { test } from 'node:test'
import { viewShift } from '../src/lib/viewshift.ts'

interface R {
  uid: string
}
const row = (uid: string): R => ({ uid })
const key = (r: R) => r.uid
const list = (n: number) => Array.from({ length: n }, (_, i) => row('u' + i))

test('rows that come or go above the view move it', () => {
  const old = list(100)
  assert.equal(viewShift(old, [row('a'), row('b'), ...old], 40, 60, key), 2)
  assert.equal(viewShift(old, old.slice(3), 40, 60, key), -3)
})

test('rows that come or go below the first row in view do not move it', () => {
  const old = list(100)
  assert.equal(viewShift(old, [...old, row('a')], 40, 60, key), 0)
  assert.equal(viewShift(old, [...old.slice(0, 50), row('a'), ...old.slice(50)], 40, 60, key), 0)
  assert.equal(viewShift(old, old.slice(0, 80), 40, 60, key), 0)
})

test('when the first row in view goes away, the next row stays in its place', () => {
  const old = list(100)
  assert.equal(viewShift(old, [...old.slice(0, 40), ...old.slice(41)], 40, 60, key), -1)
})

test('the view does not follow a row that changed and got a new place', () => {
  const old = list(100)
  // Row 40 changed, and its new value puts it at the end or at the start.
  const rest = [...old.slice(0, 40), ...old.slice(41)]
  assert.equal(viewShift(old, [...rest, row('u40')], 40, 60, key), -1)
  assert.equal(viewShift(old, [row('u40'), ...rest], 40, 60, key), 0)
})

test('a new list has new objects, so the keys give the result', () => {
  const old = list(100)
  assert.equal(viewShift(old, [row('a'), ...list(100)], 40, 60, key), 1)
  assert.equal(viewShift(old, list(100), 40, 60, key), 0)
  // The first two rows in view are not in the new list.
  assert.equal(viewShift(old, [row('a'), ...list(100).filter((_, i) => i !== 40 && i !== 41)], 40, 60, key), -1)
})

test('without a common row in view, the view does not move', () => {
  assert.equal(viewShift([], list(10), 0, 20, key), 0)
  assert.equal(viewShift(list(10), [], 0, 20, key), 0)
  const old = list(100)
  assert.equal(viewShift(old, old.slice(0, 30), 40, 60, key), 0)
  // The view is past the end of the old list.
  assert.equal(viewShift(list(5), list(5), 10, 20, key), 0)
})
