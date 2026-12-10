// JSON for the tree of a log line. This file has no imports, so the tests
// can load it.
//
// JSON.parse makes a JavaScript number from each number. An integer with
// more than 15 digits (a trace id, a snowflake id) then shows other digits
// than the line has. Where the engine gives the source text of a value,
// parseJson keeps such an integer as a BigInt, and the tree shows the
// digits of the line.

const LONG_INTEGER = /\d{16}/
const INTEGER = /^-?\d+$/

type Reviver = (this: unknown, key: string, value: unknown, context?: { source?: string }) => unknown

const keepLongIntegers: Reviver = (_key, value, context) => {
  if (typeof value === 'number' && !Number.isSafeInteger(value) && context && typeof context.source === 'string' && INTEGER.test(context.source)) {
    try {
      return BigInt(context.source)
    } catch {
      return value
    }
  }
  return value
}

export function parseJson(text: string): unknown {
  // The reviver makes the parse slower, so it is used only when the text
  // has a long run of digits.
  return LONG_INTEGER.test(text) ? JSON.parse(text, keepLongIntegers as (key: string, value: unknown) => unknown) : JSON.parse(text)
}

const rawJSON = (JSON as unknown as { rawJSON?: (text: string) => unknown }).rawJSON

export function toJson(value: unknown): string {
  return JSON.stringify(value, (_key, v) => (typeof v === 'bigint' ? (rawJSON ? rawJSON(String(v)) : Number(v)) : v), 2)
}

// A text longer than this is not read as a JSON document.
const EMBEDDED_MAX = 4_000_000

const isSpace = (c: number) => c === 32 || c === 10 || c === 13 || c === 9

// The JSON document that a text holds: an object or a list with content.
// A field of a log line often has one, for example a request body, and it
// can end with a line break. undefined: the text is not a JSON document
// (it only looks like one, or it is cut), and the tree shows it as text.
export function embeddedJson(s: string): object | undefined {
  if (s.length < 2 || s.length > EMBEDDED_MAX) return undefined
  let a = 0
  let b = s.length - 1
  while (a < b && isSpace(s.charCodeAt(a))) a++
  while (b > a && isSpace(s.charCodeAt(b))) b--
  const first = s.charCodeAt(a)
  const last = s.charCodeAt(b)
  if (!((first === 123 && last === 125) || (first === 91 && last === 93))) return undefined
  try {
    const v = parseJson(a === 0 && b === s.length - 1 ? s : s.slice(a, b + 1))
    if (v === null || typeof v !== 'object') return undefined
    for (const _ in v) return v
    return undefined
  } catch {
    return undefined
  }
}

// The number of rows that a tree with all nodes open has. A node shows at
// most cap children. A text that holds a JSON document counts as that
// document, because the tree shows it so. The count stops at limit.
export function countRows(v: unknown, limit: number, cap: number): number {
  let n = 0
  const walk = (x: unknown) => {
    if (++n >= limit) return
    if (typeof x === 'string') x = embeddedJson(x)
    if (x === null || typeof x !== 'object') return
    let i = 0
    if (Array.isArray(x)) {
      for (const y of x) {
        if (i++ >= cap || n >= limit) return
        walk(y)
      }
    } else {
      for (const k in x) {
        if (i++ >= cap || n >= limit) return
        walk((x as Record<string, unknown>)[k])
      }
    }
  }
  walk(v)
  return n
}
