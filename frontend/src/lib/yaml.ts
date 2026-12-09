// A small YAML highlighter for the output of the Go YAML encoder. It works
// line by line, which is enough for Kubernetes objects and keeps the app
// free of a large editor component.
import { escapeHtml } from './logparse'

export interface YamlLine {
  indent: number
  html: string
  text: string
}

const KEY = /^(\s*)(- )?((?:"[^"]*"|'[^']*'|[^\s:#'"][^:#]*?)):(?=\s|$)(.*)$/
const ITEM = /^(\s*)- (.*)$/

function scalar(v: string): string {
  const t = v.trim()
  if (!t) return escapeHtml(v)
  const lead = v.slice(0, v.length - v.trimStart().length)
  let cls = 'y-str'
  if (/^(true|false|null|~)$/.test(t)) cls = 'y-bool'
  else if (/^-?\d+(\.\d+)?([eE][-+]?\d+)?$/.test(t)) cls = 'y-num'
  else if (t === '{}' || t === '[]') cls = 'y-punct'
  else if (t === '|' || t === '|-' || t === '>' || t === '>-' || t === '|+') cls = 'y-punct'
  else if (t.startsWith('"') || t.startsWith("'")) cls = 'y-qstr'
  return `${lead}<span class="${cls}">${escapeHtml(t)}</span>`
}

export function highlightYaml(src: string): YamlLine[] {
  const lines = src.replace(/\n$/, '').split('\n')
  const out: YamlLine[] = []
  let blockIndent = -1
  for (const line of lines) {
    const indent = line.length - line.trimStart().length
    // Lines in a block scalar (| or >) are plain text.
    if (blockIndent >= 0) {
      if (line.trim() === '' || indent > blockIndent) {
        out.push({ indent, text: line, html: `<span class="y-block">${escapeHtml(line)}</span>` })
        continue
      }
      blockIndent = -1
    }
    if (line.trimStart().startsWith('#')) {
      out.push({ indent, text: line, html: `<span class="y-comment">${escapeHtml(line)}</span>` })
      continue
    }
    const k = KEY.exec(line)
    if (k) {
      const [, sp, dash, key, rest] = k
      let html = escapeHtml(sp)
      if (dash) html += '<span class="y-punct">- </span>'
      html += `<span class="y-key">${escapeHtml(key)}</span><span class="y-punct">:</span>`
      html += scalar(rest)
      const t = rest.trim()
      if (t === '|' || t === '|-' || t === '>' || t === '>-' || t === '|+') blockIndent = indent + (dash ? 2 : 0)
      out.push({ indent, text: line, html })
      continue
    }
    const it = ITEM.exec(line)
    if (it) {
      out.push({ indent, text: line, html: `${escapeHtml(it[1])}<span class="y-punct">- </span>${scalar(it[2])}` })
      continue
    }
    out.push({ indent, text: line, html: scalar(line) })
  }
  return out
}
