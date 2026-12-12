// The keyboard selection of a live list.
//
// The selection belongs to an object, not to a place in the list. A list
// has a sort, so a new object goes to its place, and all rows after it
// move. A selection that is a row number then points at a different
// object, and Enter opens the wrong one.

// stepSelection returns the row that the arrow keys go to, or -1 for an
// empty list. len is the number of rows and d is the step (1, -1, 20, -20).
// at is the row of the selected object, or -1 when the list does not have
// the object. last is the row that the object had before: when the object
// is gone, the keys continue from there. last is -1 when no row was
// selected.
export function stepSelection(len: number, at: number, last: number, d: number): number {
  if (len <= 0) return -1
  let from = at
  // The row at last is now the row that came after the lost object. A step
  // down goes to that row, and a step up goes to the row before it.
  if (from < 0) from = last < 0 ? -1 : d > 0 ? last - 1 : last
  return Math.min(len - 1, Math.max(0, from + d))
}
