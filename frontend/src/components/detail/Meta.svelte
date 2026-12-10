<script lang="ts">
  import JsonTree from '../JsonTree.svelte'
  import { age, localTime } from '../../lib/format'
  import { embeddedJson } from '../../lib/json'
  import { TreeState } from '../../lib/jsontree.svelte'
  import { app } from '../../lib/state.svelte'
  import type { FieldManager, Managed } from '../../lib/types'

  let { ctx, obj, managed }: { ctx: string; obj: any; managed?: Managed } = $props()

  let md = $derived(obj.metadata ?? {})
  let labels = $derived(Object.entries((md.labels ?? {}) as Record<string, string>))

  // ---- Field managers ----
  //
  // The API server records which client set each field (managedFields).
  // A dot on a label or an annotation shows its manager, and the list below
  // them gives the name of each manager.
  let managers = $derived(managed?.managers ?? [])
  const NONE: number[] = []
  type Group = 'labels' | 'annotations'
  function owners(group: Group, key: string): number[] {
    return managed?.[group]?.[key] ?? NONE
  }
  const COLORS = 6
  const color = (i: number) => `var(--m${i % COLORS})`
  // The manager under the pointer. The keys of other managers go dim.
  let hl = $state<number | null>(null)
  const dim = (group: Group, key: string) => hl !== null && !owners(group, key).includes(hl)

  function how(m: FieldManager): string {
    return m.operation + (m.subresource ? ` on /${m.subresource}` : '')
  }
  function ownerText(ids: number[]): string {
    if (!ids.length) return ''
    return 'Managed by ' + ids.map((i) => `${managers[i].manager} (${how(managers[i])})`).join(' and ')
  }

  // ---- Annotations ----
  //
  // An annotation can be long (the last applied configuration, a policy).
  // It shows its first lines, and the user opens the ones of interest.
  const SHORT_CHARS = 280
  const SHORT_LINES = 4
  const OPEN_CHARS = 100_000
  // The shortest text that gets the JSON view.
  const JSON_CHARS = 60

  interface Ann {
    key: string
    text: string
    short: string
    long: boolean
    doc: object | undefined
  }
  let annotations = $derived(
    Object.entries((md.annotations ?? {}) as Record<string, unknown>).map(([key, v]): Ann => {
      const text = String(v ?? '')
      let end = Math.min(text.length, SHORT_CHARS)
      let lines = 0
      for (let i = text.indexOf('\n'); i >= 0 && i < end; i = text.indexOf('\n', i + 1)) {
        if (++lines === SHORT_LINES) end = i
      }
      const long = end < text.length
      return { key, text, short: long ? text.slice(0, end) : text, long, doc: text.length >= JSON_CHARS ? embeddedJson(text) : undefined }
    }),
  )
  // What the user opened, for each annotation key.
  let opened = $state<Record<string, boolean>>({})
  let asTree = $state<Record<string, boolean>>({})
  const trees = new Map<string, TreeState>()
  function treeOf(key: string): TreeState {
    let t = trees.get(key)
    if (!t) trees.set(key, (t = new TreeState()))
    return t
  }
</script>

{#snippet dots(ids: number[])}
  {#each ids as i (i)}<span class="mdot" style:background={color(i)}></span>{/each}
{/snippet}

<section class="meta panel-box">
  <div class="mcol">
    {#if md.ownerReferences?.length}
      <div class="fact">
        <span class="l">Controlled by</span>
        <span class="v">
          {#each md.ownerReferences as o (o.uid)}
            <button class="linkish" onclick={() => app.openRef(ctx, o, md.namespace)}>{o.kind} {o.name}</button><br />
          {/each}
        </span>
      </div>
    {/if}
    <div class="fact">
      <span class="l">Created</span>
      <span class="v">{localTime(md.creationTimestamp)} <span class="muted">({age(md.creationTimestamp, app.now)} ago)</span></span>
    </div>
    {#if md.deletionTimestamp}
      <div class="fact"><span class="l">Deletion requested</span><span class="v tone-warn">{localTime(md.deletionTimestamp)}</span></div>
    {/if}
    {#if md.finalizers?.length}
      <div class="fact">
        <span class="l">Finalizers</span>
        <span class="v labels">{#each md.finalizers as f (f)}<span class="lchip">{f}</span>{/each}</span>
      </div>
    {/if}
    <div class="fact"><span class="l">UID</span><span class="v mono selectable uid">{md.uid}</span></div>
  </div>
  <div class="mcol wide">
    <div class="fact">
      <span class="l">Labels{#if labels.length}<span class="n num">{labels.length}</span>{/if}</span>
      {#if labels.length}
        <span class="v labels"
          >{#each labels as [k, v] (k)}{@const ids = owners('labels', k)}<span class="lchip" class:dim={dim('labels', k)} title={ownerText(ids)}
              >{@render dots(ids)}<span class="k">{k}</span>{v}</span
            >{/each}</span>
      {:else}<span class="v muted">None</span>{/if}
    </div>
    <div class="fact">
      <span class="l">Annotations{#if annotations.length}<span class="n num">{annotations.length}</span>{/if}</span>
      {#if annotations.length}
        <div class="ann">
          {#each annotations as a (a.key)}
            {@const ids = owners('annotations', a.key)}
            {@const open = !!opened[a.key]}
            {@const tree = !!a.doc && !!asTree[a.key]}
            <div class="a-row" class:dim={dim('annotations', a.key)}>
              <div class="a-head">
                <span class="a-k mono selectable" title={ownerText(ids)}>{@render dots(ids)}{a.key}</span>
                {#if a.long && !tree}
                  <button class="pill" title={open ? 'Show less' : 'Show all of the value'} onclick={() => (opened[a.key] = !open)}
                    >{open ? 'less' : `+${(a.text.length - a.short.length).toLocaleString()} chars`}</button>
                {/if}
                {#if a.doc}
                  <button
                    class="pill"
                    class:on={tree}
                    title={tree ? 'This value is a JSON document. Click to see the text.' : 'This value is a JSON document. Click to see it as a tree.'}
                    onclick={() => (asTree[a.key] = !tree)}>JSON</button>
                {/if}
              </div>
              {#if tree}
                <div class="a-tree mono selectable"><JsonTree value={a.doc} tree={treeOf(a.key)} /></div>
              {:else}
                <span class="a-v mono selectable">{open ? (a.text.length > OPEN_CHARS ? a.text.slice(0, OPEN_CHARS) : a.text) : a.short}{a.long && !open ? '…' : ''}</span>
                {#if open && a.text.length > OPEN_CHARS}
                  <span class="muted small">{(a.text.length - OPEN_CHARS).toLocaleString()} more characters are not shown. The YAML tab has all of the value.</span>
                {/if}
              {/if}
            </div>
          {/each}
        </div>
      {:else}<span class="v muted">None</span>{/if}
    </div>
    {#if managers.length}
      <div class="fact">
        <span
          class="l"
          title="The API server records which client set each field of an object (metadata.managedFields). Apply: the client used server-side apply. Update: the client used a create, update or patch request."
          >Managed by <span class="hint">the dot on a label or an annotation shows its field manager</span></span>
        <div class="mgrs" role="list">
          {#each managers as m, i (i)}
            <span
              class="mgr"
              class:on={hl === i}
              role="listitem"
              title="{m.manager}, {how(m)}{m.time ? `. Its last write to this object was on ${localTime(m.time)}.` : ''}"
              onmouseenter={() => (hl = i)}
              onmouseleave={() => (hl = null)}>
              <span class="mdot" style:background={color(i)}></span>
              <span class="mg-n mono">{m.manager}</span>
              <span class="mg-d">{how(m)}{m.time ? `, last write ${age(m.time, app.now)} ago` : ''}</span>
            </span>
          {/each}
        </div>
      </div>
    {/if}
  </div>
</section>

<style>
  .meta {
    display: grid;
    grid-template-columns: minmax(220px, 1fr) minmax(0, 2fr);
    gap: 0;
    margin-bottom: 26px;
  }
  .mcol {
    display: flex;
    flex-direction: column;
    gap: 14px;
    padding: 14px 16px;
    min-width: 0;
  }
  .mcol.wide {
    border-left: 1px solid var(--line-soft);
  }
  .uid {
    font-size: 11px;
    color: var(--text-2);
  }
  .small {
    font-size: var(--fs-sm);
  }
  .l .n {
    margin-left: 6px;
    color: var(--text-3);
    font-size: var(--fs-xs);
  }
  .hint {
    margin-left: 6px;
    font-size: var(--fs-xs);
  }
  .mdot {
    display: inline-block;
    flex: none;
    align-self: center;
    width: 6px;
    height: 6px;
    margin-right: 5px;
    border-radius: 50%;
    vertical-align: 1px;
  }
  /* A long label (a version hash) wraps as one text. As a flex row, the
     key and the value wrap in two narrow columns. */
  .lchip {
    display: inline-block;
    word-break: break-all;
  }
  .lchip,
  .a-row {
    transition: opacity 0.12s var(--ease);
  }
  .dim {
    opacity: 0.3;
  }
  .ann {
    display: flex;
    flex-direction: column;
    gap: 9px;
    margin-top: 2px;
  }
  .a-row {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .a-head {
    display: flex;
    align-items: baseline;
    flex-wrap: wrap;
    gap: 0 8px;
  }
  .a-k {
    color: var(--text-2);
    font-size: 11.5px;
    overflow-wrap: anywhere;
  }
  .a-v {
    font-size: 11.5px;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .a-tree {
    margin-top: 2px;
    padding: 4px 8px 4px 2px;
    border-radius: var(--r-md);
    background: var(--bg);
    border: 1px solid var(--line-soft);
    font-size: 11.5px;
    line-height: 1.55;
  }
  .pill {
    padding: 0 6px;
    border-radius: 8px;
    background: var(--surface-2);
    color: var(--text-2);
    font-size: 10.5px;
    line-height: 16px;
    white-space: nowrap;
    cursor: pointer;
  }
  .pill:hover,
  .pill.on {
    background: var(--selected);
    color: var(--accent);
  }
  .mgrs {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 6px;
    margin: 2px 0 0 -7px;
  }
  .mgr {
    display: inline-flex;
    align-items: baseline;
    max-width: 100%;
    padding: 1px 7px;
    border-radius: 5px;
  }
  .mgr.on {
    background: var(--hover-2);
  }
  .mg-n {
    font-size: 11.5px;
    overflow-wrap: anywhere;
  }
  .mg-d {
    margin-left: 7px;
    color: var(--text-3);
    font-size: var(--fs-sm);
    white-space: nowrap;
  }
  @media (max-width: 900px) {
    .meta {
      grid-template-columns: 1fr;
    }
    .mcol.wide {
      border-left: 0;
      border-top: 1px solid var(--line-soft);
    }
  }
</style>
