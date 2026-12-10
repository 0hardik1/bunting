import assert from 'node:assert/strict'
import { test } from 'node:test'
import { RowFilter, RowSorter, compareValues, sortValue } from '../src/lib/tablesort.ts'

function rng(seed: number) {
  return () => {
    seed = (seed * 1664525 + 1013904223) >>> 0
    return seed / 4294967296
  }
}

interface R {
  uid: string
  ord: number
  text: string
}

test('sort values: numbers by value, text in natural order', () => {
  const sorted = ['10', '9', 'b', 'a10', 'a9', '2.5', ''].map(sortValue).sort(compareValues)
  assert.deepEqual(
    sorted.map((v) => v.s),
    ['', '2.5', '9', '10', 'a9', 'a10', 'b'],
  )
})

test('the result of the incremental sort is the result of a sort of all rows', () => {
  const rnd = rng(11)
  const words = ['Running', 'Pending', 'Failed', 'Succeeded', '3', '12', '7', 'CrashLoopBackOff']
  let seq = 0
  const make = (uid: string, ord: number): R => ({ uid, ord, text: words[Math.floor(rnd() * words.length)] })
  let rows: R[] = Array.from({ length: 300 }, (_, i) => make('u' + i, seq++))
  const sorter = new RowSorter<R>((r) => r.ord)
  const valueOf = (r: R) => sortValue(r.text)
  let calls = 0
  const counted = (r: R) => {
    calls++
    return valueOf(r)
  }
  for (let step = 0; step < 300; step++) {
    const desc = step % 50 >= 25
    const spec = desc ? 'text:desc' : 'text:asc'
    // Some rows change (a new object in the same place), some go away, some are new.
    const next: R[] = []
    for (const r of rows) {
      const x = rnd()
      if (x < 0.01) continue
      next.push(x < 0.04 ? make(r.uid, r.ord) : r)
    }
    const add = Math.floor(rnd() * 4)
    for (let i = 0; i < add; i++) next.push(make('n' + seq, seq++))
    rows = next
    calls = 0
    const got = sorter.sort(rows, spec, counted, desc)
    const dir = desc ? -1 : 1
    const want = rows.slice().sort((a, b) => dir * compareValues(valueOf(a), valueOf(b)) || a.ord - b.ord)
    assert.deepEqual(got.map((r) => r.uid), want.map((r) => r.uid), `step ${step}`)
    // The value of a row that did not change is not computed again.
    if (step % 25 !== 0) assert.ok(calls < 40, `step ${step}: ${calls} values computed`)
  }
})

test('the same rows give the same array', () => {
  const sorter = new RowSorter<R>((r) => r.ord)
  const rows: R[] = [
    { uid: 'a', ord: 0, text: 'b' },
    { uid: 'b', ord: 1, text: 'a' },
  ]
  const a = sorter.sort(rows, 's', (r) => sortValue(r.text), false)
  assert.equal(sorter.sort(rows, 's', (r) => sortValue(r.text), false), a)
  assert.deepEqual(a.map((r) => r.uid), ['b', 'a'])
})

test('the filter text of a row is made one time', () => {
  let made = 0
  const f = new RowFilter<R>((r) => {
    made++
    return r.text
  })
  const r: R = { uid: 'a', ord: 0, text: 'Running' }
  assert.equal(f.haystack(r), 'running')
  assert.equal(f.haystack(r), 'running')
  assert.equal(made, 1)
})
