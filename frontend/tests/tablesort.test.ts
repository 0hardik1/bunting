import assert from 'node:assert/strict'
import { test } from 'node:test'
import { RowFilter, RowSorter, compareValues, nameValue, sortValue } from '../src/lib/tablesort.ts'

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

test('names: text in natural order, also with a digit first', () => {
  const names = ['web-10', '2048-web', '10-a', 'web-9', '2048-game', '9-a']
  // As cell text, the two names that start with 2048 are the same number.
  assert.equal(compareValues(sortValue('2048-web'), sortValue('2048-game')), 0)
  assert.deepEqual(
    names.map((n) => nameValue(n)).sort(compareValues).map((v) => v.s),
    ['9-a', '10-a', '2048-game', '2048-web', 'web-9', 'web-10'],
  )
})

test('a namespace sorts with the name as its second text', () => {
  const objs = [
    { ns: 'kube-system', name: 'coredns-9' },
    { ns: 'default', name: 'web-10' },
    { ns: 'kube', name: 'zz' },
    { ns: 'kube-system', name: 'coredns-10' },
    { ns: 'default', name: 'web-9' },
    { ns: 'kube-system', name: 'a' },
  ]
  const sorted = objs.map((o) => nameValue(o.ns, o.name)).sort(compareValues)
  assert.deepEqual(
    sorted.map((v) => v.s + '/' + v.t),
    ['default/web-9', 'default/web-10', 'kube/zz', 'kube-system/a', 'kube-system/coredns-9', 'kube-system/coredns-10'],
  )
  // Without a second text, rows with the same first text are equal.
  assert.equal(compareValues(nameValue('default'), nameValue('default')), 0)
  assert.equal(compareValues(nameValue('default', 'a'), nameValue('default')), 0)
})

test('two namespaces that the collator calls equal do not mix', () => {
  // The numeric collator reads "01" and "1" as the same number.
  assert.equal(new Intl.Collator(undefined, { numeric: true }).compare('team-01', 'team-1'), 0)
  const objs = [
    { ns: 'team-1', name: 'd' },
    { ns: 'team-01', name: 'c' },
    { ns: 'team-1', name: 'b' },
    { ns: 'team-01', name: 'a' },
  ]
  const sorted = objs.map((o) => nameValue(o.ns, o.name)).sort(compareValues)
  assert.deepEqual(
    sorted.map((v) => v.s + '/' + v.t),
    ['team-01/a', 'team-01/c', 'team-1/b', 'team-1/d'],
  )
  // Only identical texts are equal, and the order has no contradiction.
  assert.equal(compareValues(nameValue('team-1'), nameValue('team-1')), 0)
  assert.ok(compareValues(nameValue('team-01'), nameValue('team-1')) < 0)
  assert.ok(compareValues(nameValue('team-1'), nameValue('team-01')) > 0)
  assert.ok(compareValues(nameValue('team-1'), nameValue('team-2')) < 0)
  assert.ok(compareValues(nameValue('team-01'), nameValue('team-2')) < 0)
})

test('a new row goes to its place in the sort by namespace and name', () => {
  interface O {
    ns: string
    name: string
    ord: number
  }
  const sorter = new RowSorter<O>((r) => r.ord)
  const valueOf = (r: O) => nameValue(r.ns, r.name)
  // The order of the server: by namespace and name. A new row gets the next ord.
  let rows: O[] = []
  for (const ns of ['default', 'kube-system', 'web']) for (let i = 0; i < 20; i++) rows.push({ ns, name: 'pod-' + i * 2, ord: rows.length })
  const names = (rs: O[]) => rs.map((r) => r.ns + '/' + r.name)
  const first = sorter.sort(rows, 'ns', valueOf, false)
  assert.deepEqual(names(first).slice(0, 3), ['default/pod-0', 'default/pod-2', 'default/pod-4'])
  rows = [...rows, { ns: 'default', name: 'pod-3', ord: rows.length }]
  const got = names(sorter.sort(rows, 'ns', valueOf, false))
  assert.deepEqual(got.slice(0, 4), ['default/pod-0', 'default/pod-2', 'default/pod-3', 'default/pod-4'])
  assert.equal(got.length, 61)
  const want = rows.slice().sort((a, b) => compareValues(valueOf(a), valueOf(b)) || a.ord - b.ord)
  assert.deepEqual(got, names(want))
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
