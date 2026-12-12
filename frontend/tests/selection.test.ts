import assert from 'node:assert/strict'
import { test } from 'node:test'
import { stepSelection } from '../src/lib/selection.ts'

test('a step moves from the row of the selected object', () => {
  assert.equal(stepSelection(10, 3, 3, 1), 4)
  assert.equal(stepSelection(10, 3, 3, -1), 2)
  assert.equal(stepSelection(100, 3, 3, 20), 23)
  // The row of the object wins over the row that it had before: other
  // objects came before it.
  assert.equal(stepSelection(10, 5, 3, 1), 6)
})

test('a step stays in the list', () => {
  assert.equal(stepSelection(10, 9, 9, 1), 9)
  assert.equal(stepSelection(10, 0, 0, -1), 0)
  assert.equal(stepSelection(10, 3, 3, 20), 9)
  assert.equal(stepSelection(10, 3, 3, -20), 0)
  assert.equal(stepSelection(0, -1, -1, 1), -1)
  assert.equal(stepSelection(0, 4, 4, -1), -1)
})

test('without a selection, a step goes to the first rows', () => {
  assert.equal(stepSelection(10, -1, -1, 1), 0)
  assert.equal(stepSelection(10, -1, -1, -1), 0)
  assert.equal(stepSelection(100, -1, -1, 20), 19)
})

test('when the selected object is gone, a step continues from its place', () => {
  // The object was in row 5. The object that came after it is now in row 5.
  assert.equal(stepSelection(9, -1, 5, 1), 5)
  assert.equal(stepSelection(9, -1, 5, -1), 4)
  // The object was in the last row.
  assert.equal(stepSelection(9, -1, 9, 1), 8)
  assert.equal(stepSelection(9, -1, 9, -1), 8)
  // The object was in the first row.
  assert.equal(stepSelection(9, -1, 0, 1), 0)
  assert.equal(stepSelection(9, -1, 0, -1), 0)
})
