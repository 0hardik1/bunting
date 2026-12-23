// The scroll position of a live list.
//
// A list has a sort, so a new object goes to its place, and all rows after
// it move down. When that place is above the view, the rows in view must
// not move: a click could then open the wrong object.

// viewShift returns how many rows the content of the view moved when the
// list changed from old to next. The list then scrolls by the same number
// of rows, and the rows in view stay where they are. first is the first row
// in view, and end is the row after the last one.
//
// The first row in view that is the same object in both lists gives the
// result. A row whose object did not change keeps its sort value, so only
// other rows can move it. A row that changed can go to a different place
// in the list, for example in a sort by status, and the view must not
// follow it.
export function viewShift<T>(old: T[], next: T[], first: number, end: number, key: (item: T) => string): number {
  const from = Math.max(0, first)
  const to = Math.min(old.length, end)
  for (let i = from; i < to; i++) {
    if (next[i] === old[i]) return 0
    const j = next.indexOf(old[i])
    if (j >= 0) return j - i
  }
  // No object in view is the same. This is usual when a new list replaces
  // all rows. Use the first row in view that has the same key in both lists.
  const at = new Map<string, number>()
  for (let i = from; i < to; i++) at.set(key(old[i]), i)
  if (!at.size) return 0
  let best = to
  let shift = 0
  for (let j = 0; j < next.length && best > from; j++) {
    const i = at.get(key(next[j]))
    if (i !== undefined && i < best) {
      best = i
      shift = j - i
    }
  }
  return shift
}
