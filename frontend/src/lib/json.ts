// JSON for the tree of a log line.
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
