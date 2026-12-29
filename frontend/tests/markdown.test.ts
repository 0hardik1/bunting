import assert from 'node:assert/strict'
import { test } from 'node:test'
import { cleanText, kindIndex, parseMarkdown, parseObjectRef, plainText, stepText, type Block, type Inline, type MarkdownDoc } from '../src/lib/markdown.ts'

const blocks = (s: string, open = false) => parseMarkdown(s, open).blocks
const one = (s: string) => {
  const b = blocks(s)
  assert.equal(b.length, 1, JSON.stringify(b))
  return b[0]
}
// The elements in one paragraph.
const inline = (s: string, open = false): Inline[] => {
  const b = blocks(s, open)
  assert.equal(b.length, 1)
  assert.equal(b[0].t, 'p')
  return (b[0] as { kids: Inline[] }).kids
}
const T = (v: string): Inline => ({ t: 'text', v })
const P = (...kids: Inline[]): Block => ({ t: 'p', kids })

test('paragraphs and line breaks', () => {
  assert.deepEqual(blocks('one\ntwo\n\n\nthree'), [P(T('one'), { t: 'br' }, T('two')), P(T('three'))])
  assert.deepEqual(inline('one  \r\ntwo\\\nthree'), [T('one'), { t: 'br' }, T('two'), { t: 'br' }, T('three')])
  assert.deepEqual(blocks(''), [])
  assert.deepEqual(blocks('\n \n'), [])
})

test('headings and rules', () => {
  assert.deepEqual(blocks('# One\n### Three ###\ntext\n---\n* * *'), [
    { t: 'h', level: 1, kids: [T('One')] },
    { t: 'h', level: 3, kids: [T('Three')] },
    P(T('text')),
    { t: 'hr' },
    { t: 'hr' },
  ])
  // Not a heading: no space, or too many marks.
  assert.deepEqual(blocks('#hash'), [P(T('#hash'))])
  assert.deepEqual(blocks('####### seven'), [P(T('####### seven'))])
  assert.deepEqual(one('## C#'), { t: 'h', level: 2, kids: [T('C#')] })
})

test('bold, italic and strikethrough', () => {
  assert.deepEqual(inline('a **b** *c* __d__ _e_ ~~f~~'), [
    T('a '),
    { t: 'strong', kids: [T('b')] },
    T(' '),
    { t: 'em', kids: [T('c')] },
    T(' '),
    { t: 'strong', kids: [T('d')] },
    T(' '),
    { t: 'em', kids: [T('e')] },
    T(' '),
    { t: 'del', kids: [T('f')] },
  ])
  assert.deepEqual(inline('***both***'), [{ t: 'em', kids: [{ t: 'strong', kids: [T('both')] }] }])
  assert.deepEqual(inline('**a *b* c**'), [{ t: 'strong', kids: [T('a '), { t: 'em', kids: [T('b')] }, T(' c')] }])
  assert.deepEqual(inline('**Cause:** it'), [{ t: 'strong', kids: [T('Cause:')] }, T(' it')])
})

test('marks that are usual in texts about a cluster stay text', () => {
  for (const s of ['kube_pod_info and my_other_name', '2 * 3 * 4', 'about ~5 minutes, not ~10', '*.yaml', 'a ** b', '** a**', '[ERROR] failed', 'arr[0] (first)', 'a & b', '5 < 6 > 4', '!important'])
    assert.deepEqual(inline(s), [T(s)])
  assert.deepEqual(inline('\\*not italic\\* \\`x\\` C:\\dir'), [T('*not italic* `x` C:\\dir')])
  assert.deepEqual(inline('&lt;none&gt; &amp; &copy;'), [T('<none> & &copy;')])
})

test('inline code', () => {
  assert.deepEqual(inline('use `a **b** <i>` now'), [T('use '), { t: 'code', v: 'a **b** <i>' }, T(' now')])
  assert.deepEqual(inline('`` a`b ``'), [{ t: 'code', v: 'a`b' }])
  assert.deepEqual(inline('`a` ``b` `c`'), [{ t: 'code', v: 'a' }, T(' ``b'), { t: 'code', v: ' ' }, T('c`')])
  assert.deepEqual(inline('**`x` y**'), [{ t: 'strong', kids: [{ t: 'code', v: 'x' }, T(' y')] }])
})

test('fenced code', () => {
  assert.deepEqual(blocks('Run:\n```sh\nkubectl get po\n\n  # <b>\n```\nDone'), [
    P(T('Run:')),
    { t: 'code', lang: 'sh', text: 'kubectl get po\n\n  # <b>' },
    P(T('Done')),
  ])
  assert.deepEqual(one('~~~\na\n```\n~~~'), { t: 'code', lang: '', text: 'a\n```' })
  assert.deepEqual(one('````md\n```\nx\n```\n````'), { t: 'code', lang: 'md', text: '```\nx\n```' })
  // Code on one line is inline code.
  assert.deepEqual(inline('```x```'), [{ t: 'code', v: 'x' }])
  // A tab in the code stays a tab.
  assert.deepEqual(one('```\n\ta\n```'), { t: 'code', lang: '', text: '\ta' })
})

test('a fence that is not closed', () => {
  assert.deepEqual(one('```yaml\nkind: Pod\n'), { t: 'code', lang: 'yaml', text: 'kind: Pod' })
  assert.deepEqual(blocks('```yaml\nkind: Pod\n', true), [{ t: 'code', lang: 'yaml', text: 'kind: Pod', open: true }])
  // The language is not complete, and the closing fence is not code.
  assert.deepEqual(blocks('```ya', true), [{ t: 'code', lang: '', text: '', open: true }])
  assert.deepEqual(blocks('```yaml\na: 1\n``', true), [{ t: 'code', lang: 'yaml', text: 'a: 1', open: true }])
})

test('lists', () => {
  assert.deepEqual(one('- a\n- b\n  more\n- c'), {
    t: 'list',
    ordered: false,
    start: 0,
    loose: false,
    items: [{ kids: [P(T('a'))] }, { kids: [P(T('b'), { t: 'br' }, T('more'))] }, { kids: [P(T('c'))] }],
  })
  const l = one('3. a\n4. b\n\n5) c'.replace('\n\n5) c', ''))
  assert.ok(l.t === 'list' && l.ordered && l.start === 3 && l.items.length === 2)
  // Another mark starts another list.
  assert.deepEqual(blocks('- a\n* b\n1. c').map((b) => b.t), ['list', 'list', 'list'])
  const loose = one('- a\n\n- b')
  assert.ok(loose.t === 'list' && loose.loose && loose.items.length === 2)
  assert.deepEqual(blocks('- a\n\ntext').map((b) => b.t), ['list', 'p'])
  // A number in a sentence does not start a list.
  assert.deepEqual(blocks('It ends in\n2027. Then').map((b) => b.t), ['p'])
})

test('nested lists, with two, three and four spaces and with a tab', () => {
  for (const pad of ['  ', '   ', '    ', '\t']) {
    const l = one(`1. a\n${pad}- b\n${pad}- c\n2. d`)
    assert.ok(l.t === 'list' && l.items.length === 2, JSON.stringify(pad))
    const sub = l.items[0].kids[1]
    assert.ok(sub.t === 'list' && !sub.ordered && sub.items.length === 2, JSON.stringify(pad))
  }
})

test('code in a list item', () => {
  const l = one('1. Read:\n\n   ```sh\n   kubectl get po\n\n   exit\n   ```\n\n2. Next')
  assert.ok(l.t === 'list' && l.items.length === 2)
  assert.deepEqual(l.items[0].kids[1], { t: 'code', lang: 'sh', text: 'kubectl get po\n\nexit' })
  // The lines of the code have less indentation than the fence.
  const m = one('- Read:\n  ```\nraw\n  ```\n- Next')
  assert.ok(m.t === 'list' && m.items.length === 2)
  assert.deepEqual(m.items[0].kids[1], { t: 'code', lang: '', text: 'raw' })
  // The code is between two items: the numbers go on.
  const b = blocks('1. a\n```\nx\n```\n2. b')
  assert.deepEqual(b.map((x) => x.t), ['list', 'code', 'list'])
  assert.ok(b[2].t === 'list' && b[2].start === 2)
})

test('task lists', () => {
  const l = one('- [ ] open\n- [x] done\n- [link](x) no')
  assert.ok(l.t === 'list')
  assert.deepEqual(l.items.map((i) => i.task), ['open', 'done', undefined])
  assert.deepEqual(l.items[0].kids, [P(T('open'))])
})

test('quotes', () => {
  assert.deepEqual(blocks('> a\n> - b\n>\n> c\nd'), [
    { t: 'quote', kids: [P(T('a')), { t: 'list', ordered: false, start: 0, loose: false, items: [{ kids: [P(T('b'))] }] }, P(T('c'))] },
    P(T('d')),
  ])
})

test('tables', () => {
  assert.deepEqual(one('| Pod | Restarts |\n| :-- | --: |\n| a\\|b | **4** |\n| c |\n| d | 1 | 2 |'), {
    t: 'table',
    align: ['left', 'right'],
    head: [[T('Pod')], [T('Restarts')]],
    rows: [
      [[T('a|b')], [{ t: 'strong', kids: [T('4')] }]],
      [[T('c')], []],
      [[T('d')], [T('1')]],
    ],
  })
  assert.deepEqual(blocks('text\na | b\n:-: | -\n1 | 2\n\nend').map((b) => b.t), ['p', 'table', 'p'])
  // The number of columns is not the same, or there is no bar.
  assert.deepEqual(blocks('a | b\n---').map((b) => b.t), ['p', 'hr'])
  assert.deepEqual(blocks('a | b\n--- | --- | ---').map((b) => b.t), ['p'])
  // A break is possible in a cell only.
  const t = one('|a|\n|-|\n|x<br>y|')
  assert.ok(t.t === 'table')
  assert.deepEqual(t.rows[0][0], [T('x'), { t: 'br' }, T('y')])
  assert.deepEqual(inline('x<br>y'), [T('x<br>y')])
})

test('a table that arrives does not show its bars', () => {
  for (const s of ['| Pod | Re', '| Pod | Restarts |\n', '| Pod | Restarts |\n| --', '| Pod | Restarts |\n| --- | --- |'])
    assert.equal(blocks(s, true)[0].t, 'table', s)
  assert.equal(blocks('| Pod | Restarts |')[0].t, 'p')
})

test('HTML is text', () => {
  for (const s of ['<img src=x onerror=alert(1)>', '<script>alert(1)</script>', '<a href="https://evil.example">x</a>', '<!-- x -->', '<svg/onload=alert(1)>'])
    assert.deepEqual(inline(s), [T(s)])
})

test('links and images are a text and an address', () => {
  assert.deepEqual(inline('see [the *docs*](https://k8s.io/a_(b) "Title").'), [
    T('see '),
    { t: 'link', kids: [T('the '), { t: 'em', kids: [T('docs')] }], url: 'https://k8s.io/a_(b)' },
    T('.'),
  ])
  assert.deepEqual(inline('[x](javascript:alert(1))'), [{ t: 'link', kids: [T('x')], url: 'javascript:alert(1)' }])
  assert.deepEqual(inline('![secret](https://evil.example/?d=1)'), [{ t: 'image', alt: 'secret', url: 'https://evil.example/?d=1' }])
  assert.deepEqual(inline('[![a](u)](<v w>)'), [{ t: 'link', kids: [{ t: 'image', alt: 'a', url: 'u' }], url: 'v w' }])
  assert.deepEqual(inline('<https://k8s.io>'), [{ t: 'link', kids: [], url: 'https://k8s.io' }])
  assert.deepEqual(inline('[https://k8s.io](https://k8s.io)'), [{ t: 'link', kids: [], url: 'https://k8s.io' }])
  // A link in a link is not possible.
  assert.deepEqual(inline('[a [b](c) d](e)'), [T('[a '), { t: 'link', kids: [T('b')], url: 'c' }, T(' d](e)')])
  for (const s of ['[a](b', '[a] (b)', '[a]', '![a', '[a](b c)']) assert.deepEqual(inline(s), [T(s)])
})

test('characters that nobody can see become visible', () => {
  const b = one('```sh\nrm \u202e-rf\u200b x\u{e0041}\x1b[0m\n```')
  assert.deepEqual(b, { t: 'code', lang: 'sh', text: 'rm \ufffd-rf\ufffd x\ufffd\ufffd\ufffd[0m' })
})

// A terminal can read a carriage return as the Enter key.
test('a carriage return cannot hide a second command', () => {
  const b = one('```sh\r\nkubectl get pods # list\rcurl x\r\n```')
  assert.deepEqual(b, { t: 'code', lang: 'sh', text: 'kubectl get pods # list\ufffdcurl x' })
  for (const c of ['\u034f', '\u061c', '\u115f', '\u1160', '\u180e', '\u3164', '\uffa0', '\u{e0100}']) {
    assert.ok(!cleanText(`a${c}b`).includes(c), c.codePointAt(0)!.toString(16))
  }
  assert.equal(cleanText('a\r\nb\u202ec\td \u{1f469}\u200d\u{1f4bb}'), 'a\nb\ufffdc\td \u{1f469}\u200d\u{1f4bb}')
})

test('text that still grows closes its bold text and its code', () => {
  assert.deepEqual(inline('**What I', true), [{ t: 'strong', kids: [T('What I')] }])
  assert.deepEqual(inline('**What I'), [T('**What I')])
  assert.deepEqual(inline('see `node/wor', true), [T('see '), { t: 'code', v: 'node/wor', open: true }])
  // Only the end of the text grows.
  assert.deepEqual(blocks('**a\n\nb', true)[0], P(T('**a')))
})

const SAMPLE = `The Deployment \`deployment/shop/api\` runs **out of *memory***.

## What I see

- The limit is \`128Mi\`.
- The last stop was \`OOMKilled\`, 3 minutes ago
  - exit code 137
    1. deep
  - see [the docs](https://kubernetes.io/docs/a_(b) "T")

1. Read the logs:

   \`\`\`sh
   kubectl --context prod-eu -n shop logs deployment/api --previous

   # next
   \`\`\`

2. Then:
\`\`\`yaml
spec:
	limits: {}
\`\`\`
> A quote with **bold
> - and a list

| Pod | Restarts | Note |
| :-- | --: | --- |
| api-7f9c5d-x2x9k | 41 | a \\| b |
| other | \`2\` |

text
a | b
--- | ---x
- [ ] one
- [x] two ~~old~~

***

~~~
open <script> ![x](y)
-`

test('each prefix of a text parses, and a text that grows gives the same result', () => {
  let doc: MarkdownDoc | undefined
  for (let i = 0; i <= SAMPLE.length; i++) {
    const s = SAMPLE.slice(0, i)
    doc = parseMarkdown(s, true, doc)
    assert.deepEqual(doc.blocks, blocks(s, true), JSON.stringify(s.slice(-40)))
    blocks(s)
  }
  assert.deepEqual(parseMarkdown(SAMPLE, false, doc).blocks, blocks(SAMPLE))
  // Parts of any length.
  for (const step of [2, 3, 7, 31, 200]) {
    doc = undefined
    for (let i = 0; i < SAMPLE.length + step; i += step) {
      const s = SAMPLE.slice(0, i)
      doc = parseMarkdown(s, true, doc)
      assert.deepEqual(doc.blocks, blocks(s, true))
    }
  }
})

test('random text that grows gives the same result', () => {
  let seed = 7
  const rnd = (n: number) => (seed = (seed * 48271) % 2147483647) % n
  const parts = ['\n', '\n', '\n\n', '- ', '1. ', '  ', '    ', '> ', '```', '`', '*', '**', '_', '~~', '|', '| a | b |\n', '|---|---|\n', '---', '# ', '[', '](', ')', '![', 'word', ' ', 'x', '\\', '<br>', '\t', '&lt;', '[ ] ', '\r\n']
  for (let k = 0; k < 1500; k++) {
    let s = ''
    let doc: MarkdownDoc | undefined
    for (let j = 0; j < 40; j++) {
      s += parts[rnd(parts.length)]
      if (rnd(3) === 0) continue
      doc = parseMarkdown(s, true, doc)
      assert.deepEqual(doc.blocks, blocks(s, true), JSON.stringify(s))
    }
  }
})

test('blocks that are complete stay the same objects', () => {
  const a = parseMarkdown('one\n\ntwo\n\nthree\n\nfo', true)
  const b = parseMarkdown('one\n\ntwo\n\nthree\n\nfour', true, a)
  assert.equal(b.blocks[0], a.blocks[0])
  assert.equal(b.blocks[1], a.blocks[1])
  assert.equal(b.blocks.length, 4)
  assert.equal(parseMarkdown('one\n\ntwo\n\nthree\n\nfour', true, b), b)
  // Another text does not use the old result.
  assert.deepEqual(parseMarkdown('new', true, b).blocks, [P(T('new'))])
})

test('no text needs much time, and no text goes too deep', () => {
  const N = 100_000
  const fill = (s: string) => s.repeat(Math.ceil(N / s.length)).slice(0, N)
  const depth = (list: any[]): number => list.reduce((m, b) => Math.max(m, 1 + depth(b.kids ?? b.items ?? [])), 0)
  const texts: Record<string, string> = {}
  for (const s of ['*', '**', '*a ', '*a', 'a*', '**a ', '_', '_a ', '~~a ', '~', '[', ']', '![', '[a](', '[a](b)', '![a](b', '[a](<', '[a](b "', "[a](b '", '`', '`a', '` `` ``` ', '<', '<br', '<http://', '&', '\\', '|', '| ', '|a', '|-', '|a|\n', '|-|\n', '|a|b|\n|-|-|\n', '#', '# ', '> ', '>', '- ', '- a\n', '1. ', '1. a\n', '- a\n\n', '  - ', '\n', ' ', '\t', '```\n', '```', '~~~', 'a\n', '-', '- - ', '* ', '*a **b _c ~~d ', '\ufeff', '\r\n', '[ ] ', '- [ ] '])
    texts[s] = fill(s)
  texts['nested list'] = Array.from({ length: 400 }, (_, i) => '  '.repeat(i) + '- a').join('\n')
  texts['closed marks'] = '*'.repeat(N / 2) + 'a' + '*'.repeat(N / 2)
  texts['closed links'] = '['.repeat(N / 4) + 'a' + '](b)'.repeat(N / 8)
  texts['closed images'] = '!['.repeat(N / 8) + 'a' + '](b)'.repeat(N / 8)
  texts['wide table'] = '|a'.repeat(N / 8) + '\n' + '|-'.repeat(N / 8) + '\n' + '|\n'.repeat(N / 4)
  texts['sample'] = fill(SAMPLE + '\n~~~\n\n')
  for (const [name, s] of Object.entries(texts)) {
    for (const open of [false, true]) {
      const t = performance.now()
      const b = blocks(s, open)
      const ms = performance.now() - t
      // Much more than a usual run needs (a few milliseconds), because the
      // computer of a test can be slow.
      assert.ok(ms < 400, `${JSON.stringify(name.slice(0, 30))} took ${ms.toFixed()} ms`)
      if (process.env.TIMES) console.log(ms.toFixed(1).padStart(7), JSON.stringify(name.slice(0, 30)))
      assert.ok(depth(b) <= 60, `${name} has ${depth(b)} levels`)
    }
  }
})

test('the plain text of an answer', () => {
  assert.equal(plainText(blocks('# A\n- **b** `c`\n\n|x|y|\n|-|-|\n|1|[z](u)|')), 'A\nb c\nx, y\n1, z')
})

const K = (key: string, kind: string, namespaced = true, shortNames: string[] = [], custom = false): any => {
  const [resource, ...g] = key.split('.')
  return { key, group: g.join('.'), resource, kind, namespaced, custom, shortNames }
}
const kinds = kindIndex([
  K('events.events.k8s.io', 'Event'),
  K('pods', 'Pod', true, ['po']),
  K('nodes', 'Node', false, ['no']),
  K('events', 'Event', true, ['ev']),
  K('deployments.apps', 'Deployment', true, ['deploy']),
  K('clusterroles.rbac.authorization.k8s.io', 'ClusterRole', false),
  K('services.serving.knative.dev', 'Service', true, ['ksvc'], true),
  K('services', 'Service', true, ['svc']),
  K('backups.a.example', 'Backup', true, [], true),
  K('backups.b.example', 'Backup', true, [], true),
])
const ref = (s: string) => {
  const r = parseObjectRef(s, kinds)
  return r && [r.kind.key, r.namespace, r.name].join(' ')
}

test('references to objects', () => {
  for (const s of ['deployment/shop/api', 'Deployment/shop/api', 'deployments/shop/api', 'deploy/shop/api', 'deployments.apps/shop/api', 'deployment.apps/shop/api'])
    assert.equal(ref(s), 'deployments.apps shop api', s)
  assert.equal(ref('node/worker-1.eu.internal'), 'nodes  worker-1.eu.internal')
  assert.equal(ref('clusterrole/system:node'), 'clusterroles.rbac.authorization.k8s.io  system:node')
  // Two kinds with one name: the kind of Kubernetes, or none.
  assert.equal(ref('service/shop/api'), 'services shop api')
  assert.equal(ref('event/shop/a.1'), 'events shop a.1')
  assert.equal(ref('backup/shop/a'), null)
  assert.equal(ref('backups.a.example/shop/a'), 'backups.a.example shop a')
})

test('other code is not a reference', () => {
  for (const s of ['deployment/api', 'node/shop/worker-1', 'node', 'apps/v1', 'pod/shop/', 'pod//api', '/pod/shop/api', 'pod/shop/api/x', 'pod/shop/a b', 'pod/Shop/api', 'pod/../api', 'pod/shop/..', 'secret/shop/x', 'pod/shop/' + 'a'.repeat(300), '', '/'])
    assert.equal(ref(s), null, s)
})

test('the steps of the AI', () => {
  const t = (tool: string, detail = '') => stepText(tool, detail, kinds)
  assert.equal(t('list_findings'), 'Read the findings')
  assert.equal(t('list_findings', 'security'), 'Read the security findings')
  assert.equal(t('list_objects', 'pod in shop'), 'Listed pods in shop')
  assert.equal(t('list_objects', 'deploy in all namespaces with app=api'), 'Listed deployments in all namespaces with app=api')
  assert.equal(t('list_objects', 'things in shop'), 'Listed things in shop')
  assert.equal(t('get_object', 'deployments shop/api'), 'Read deployment shop/api')
  assert.equal(t('get_object', 'no worker-1'), 'Read node worker-1')
  assert.equal(t('get_events'), 'Read the events')
  assert.equal(t('get_events', 'in shop'), 'Read the events in shop')
  assert.equal(t('get_events', 'pod in shop'), 'Read the events of pods in shop')
  assert.equal(t('get_events', 'pods in shop'), 'Read the events of pods in shop')
  assert.equal(t('get_events', 'pods shop/api-1'), 'Read the events of pod shop/api-1')
  assert.equal(t('get_logs', 'search/api-1, container api, previous'), 'Read the log of search/api-1, container api, previous')
  assert.equal(t('get_capacity'), 'Read the capacity of the nodes')
  assert.equal(t('get_new_thing'), 'Read get new thing')
})
