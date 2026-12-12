// Each context gets a signal flag. The shapes and the five colors come from
// the International Code of Signals, so that two clusters are easy to tell
// apart at a glance, also in a small size.
import type { ContextPrefs } from './types'

export const FLAG_COLORS: Record<string, string> = {
  red: '#d8322a',
  yellow: '#f5c331',
  blue: '#2459c9',
  white: '#f3f2ec',
  black: '#18191d',
}

export const COLOR_NAMES = Object.keys(FLAG_COLORS)

export const PATTERNS = [
  { id: 0, name: 'Border' },
  { id: 1, name: 'Halves' },
  { id: 2, name: 'Bands' },
  { id: 3, name: 'Cross' },
  { id: 4, name: 'Saltire' },
  { id: 5, name: 'Quarters' },
  { id: 6, name: 'Diagonal' },
  { id: 7, name: 'Tricolor' },
  { id: 8, name: 'Stripes' },
  { id: 9, name: 'Disc' },
  { id: 10, name: 'Checks' },
  { id: 11, name: 'Center band' },
]

export interface FlagSpec {
  pattern: number
  colors: string[]
}

// Pairs that have enough contrast with each other.
const PAIRS: [string, string][] = []
for (const a of COLOR_NAMES) {
  for (const b of COLOR_NAMES) {
    if (a === b) continue
    if ((a === 'blue' && b === 'black') || (a === 'black' && b === 'blue')) continue
    if ((a === 'red' && b === 'black') || (a === 'black' && b === 'red')) continue
    PAIRS.push([a, b])
  }
}

function fnv(s: string): number {
  let h = 0x811c9dc5
  for (let i = 0; i < s.length; i++) {
    h ^= s.charCodeAt(i)
    h = Math.imul(h, 0x01000193)
  }
  return h >>> 0
}

export function autoFlag(name: string): FlagSpec {
  const h = fnv(name)
  const pattern = h % PATTERNS.length
  const [a, b] = PAIRS[(h >>> 8) % PAIRS.length]
  const third = COLOR_NAMES.find((c) => c !== a && c !== b && c !== 'black') ?? 'white'
  return { pattern, colors: [a, b, third] }
}

export function flagFor(name: string, prefs?: ContextPrefs): FlagSpec {
  if (prefs?.custom && prefs.colors && prefs.colors.length >= 2) {
    const c = [...prefs.colors]
    if (c.length < 3) c.push(COLOR_NAMES.find((x) => !c.includes(x) && x !== 'black') ?? 'white')
    return { pattern: prefs.pattern ?? 0, colors: c }
  }
  return autoFlag(name)
}

export function hex(name: string): string {
  return FLAG_COLORS[name] ?? name
}

// The band at the top of a cluster view repeats the flag colors in short
// segments, like a line of pennants. One long segment for each color looks
// like a progress bar that stopped.
const BAND_SEGMENT = 48

export function bandGradient(f: FlagSpec): string {
  const cs = f.pattern === 7 ? f.colors.slice(0, 3) : f.colors.slice(0, 2)
  return `repeating-linear-gradient(90deg, ${cs
    .map((c, i) => `${hex(c)} ${i * BAND_SEGMENT}px ${(i + 1) * BAND_SEGMENT}px`)
    .join(', ')})`
}
