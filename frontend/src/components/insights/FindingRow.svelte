<script lang="ts">
  import Icon from '../Icon.svelte'
  import CodeText from './CodeText.svelte'
  import SeverityMark from './SeverityMark.svelte'
  import SnoozeForm from './SnoozeForm.svelte'
  import { copyText } from '../../lib/api'
  import { age, localTime } from '../../lib/format'
  import { hiddenObjects, packLabel } from '../../lib/insightsreport'
  import { app } from '../../lib/state.svelte'
  import type { Finding } from '../../lib/types'

  let {
    f,
    ctx,
    now,
    open,
    showPack = false,
    flash = false,
    onask,
    ontoggle,
    onsnooze,
    onrestore,
  }: {
    f: Finding
    ctx: string
    now: number
    open: boolean
    showPack?: boolean
    // The user came here from a link of the summary.
    flash?: boolean
    // Not there when the AI is off.
    onask?: () => void
    ontoggle: () => void
    // The user can snooze only an active finding.
    onsnooze?: (days: number, reason: string) => Promise<boolean>
    onrestore?: () => void
  } = $props()

  const FIRST = 5
  let all = $state(false)
  let form = $state<'snooze' | 'accept' | null>(null)
  let copied = $state(-1)

  let objects = $derived(open ? (all ? (f.objects ?? []) : (f.objects ?? []).slice(0, FIRST)) : [])
  let when = $derived.by(() => {
    if (f.resolvedAt) return { text: `resolved ${age(f.resolvedAt, now)} ago`, title: `Resolved ${localTime(f.resolvedAt)}` }
    if (f.snooze) return f.snooze.until ? { text: `until ${day(f.snooze.until)}`, title: localTime(f.snooze.until) } : { text: 'accepted', title: `Accepted ${localTime(f.snooze.at)}` }
    return { text: age(f.firstSeen, now), title: f.firstSeen ? `First seen ${localTime(f.firstSeen)}` : '' }
  })

  function day(ts: string): string {
    return new Date(ts).toLocaleDateString(undefined, { day: 'numeric', month: 'short' })
  }

  function copy(i: number, text: string) {
    copyText(text)
    copied = i
    setTimeout(() => (copied = -1), 1400)
  }

  async function save(days: number, reason: string) {
    if (await onsnooze?.(days, reason)) form = null
  }
</script>

<div class="row" class:open class:flash class:past={!!f.resolvedAt || !!f.snooze} data-finding={f.id}>
  <div class="head">
    <button class="toggle" aria-expanded={open} onclick={ontoggle}>
      <SeverityMark severity={f.severity} />
      <span class="main">
        <span class="t1"><span class="title">{f.title}</span>{#if f.new && !f.resolvedAt}<span class="new">New</span>{/if}</span>
        {#if !open}<span class="t2">{f.snooze?.reason ? `Reason: ${f.snooze.reason}` : f.detail.replaceAll('`', '')}</span>{/if}
      </span>
      {#if showPack}<span class="meta pack">{packLabel(f.pack)}</span>{/if}
      <span class="meta ns" title={f.namespace ? `Namespace ${f.namespace}` : ''}>{f.namespace ?? ''}</span>
      <span class="meta when num" title={when.title}>{when.text}</span>
      <span class="chev"><Icon name="chevron-right" size={14} /></span>
    </button>
    {#if onrestore}<button class="btn again" onclick={onrestore}>Show again</button>{/if}
  </div>

  {#if open}
    <div class="body">
      <p class="detail selectable"><CodeText text={f.detail} /></p>
      {#if f.snooze}
        <p class="quiet selectable">
          {f.snooze.until ? `Snoozed until ${localTime(f.snooze.until)}` : `Risk accepted ${localTime(f.snooze.at)}`}. {f.snooze.reason ? `Reason: ${f.snooze.reason}` : 'No reason given.'}
        </p>
      {/if}

      {#if f.evidence?.length}
        <h4>Evidence</h4>
        <ul class="evidence selectable">
          {#each f.evidence as e, i (i)}<li><CodeText text={e} /></li>{/each}
        </ul>
      {/if}

      {#if objects.length}
        <h4>{f.count === 1 ? 'Object' : `Objects (${f.count})`}</h4>
        <ul class="objects">
          {#each objects as o, i (i)}
            {@const label = o.namespace && o.namespace !== f.namespace ? `${o.namespace}/${o.name}` : o.name}
            <li>
              <span class="kind">{o.kind}</span>
              <!-- The cluster can have no page for a kind, for example when
                   its API group did not answer. -->
              {#if app.kind(ctx, o.key)}
                <button class="linkish" title={label} onclick={() => app.openObject(ctx, o.key, o.namespace ?? '', o.name)}>{label}</button>
              {:else}
                <span class="nolink selectable" title={label}>{label}</span>
              {/if}
              {#if o.note}<span class="note" title={o.note}>{o.note}</span>{/if}
            </li>
          {/each}
        </ul>
        {#if !all && (f.objects?.length ?? 0) > FIRST}
          <button class="linkish more" onclick={() => (all = true)}>Show all {f.objects!.length}</button>
        {:else if hiddenObjects(f)}
          <p class="quiet">These are the first {f.objects!.length} of {f.count} objects.</p>
        {/if}
      {/if}

      {#each f.fixes ?? [] as x, i (i)}
        <div class="fix">
          <div class="fix-head">
            <h4>{x.label}</h4>
            <button class="copy" onclick={() => copy(i, x.text)}><Icon name={copied === i ? 'check' : 'copy'} size={13} />{copied === i ? 'Copied' : 'Copy'}</button>
          </div>
          <pre class="code-block">{x.text.replace(/\n+$/, '')}</pre>
          {#if x.changes}
            <p class="caution"><Icon name="alert" size={14} /><span>This changes the cluster. Bunting does not run it.{x.note ? ` ${x.note}` : ''}</span></p>
          {:else if x.note}
            <p class="quiet">{x.note}</p>
          {/if}
        </div>
      {/each}

      {#if form}
        <SnoozeForm mode={form} onsave={save} oncancel={() => (form = null)} />
      {:else if onask || onsnooze}
        <div class="actions">
          {#if onask}<button class="btn" onclick={onask}><Icon name="chat" size={14} />Ask</button>{/if}
          {#if onsnooze}
            <button class="btn" onclick={() => (form = 'snooze')}><Icon name="snooze" size={14} />Snooze</button>
            <button class="btn" onclick={() => (form = 'accept')}>Accept the risk</button>
          {/if}
        </div>
      {/if}
    </div>
  {/if}
</div>

<style>
  .row {
    border-bottom: 1px solid var(--line-soft);
    scroll-margin: 12px 0;
  }
  .row:last-child {
    border-bottom: 0;
  }
  .row.flash {
    animation: flash 1.6s ease-out;
  }
  @keyframes flash {
    from {
      background: var(--selected);
    }
  }
  .head {
    display: flex;
    align-items: center;
  }
  .toggle {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: 12px;
    min-height: 46px;
    padding: 6px 12px 6px 14px;
    text-align: left;
  }
  .row:not(.open) > .head:hover {
    background: var(--hover);
  }
  /* An open title can have many lines. The other parts then stay next to
     its first line. */
  .open .toggle {
    align-items: flex-start;
    padding: 13px 12px 6px 14px;
  }
  .open .t1 {
    align-items: flex-start;
  }
  .open .toggle > :global(.mark),
  .open .chev {
    margin-top: 2px;
  }
  .open .again {
    align-self: flex-start;
    margin-top: 10px;
  }
  .toggle:focus-visible {
    box-shadow: inset 0 0 0 2px var(--accent);
  }
  .main {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .t1 {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }
  .title {
    min-width: 0;
    font-weight: 500;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .open .title {
    font-weight: 600;
    white-space: normal;
    overflow-wrap: anywhere;
  }
  .t2 {
    color: var(--text-2);
    font-size: var(--fs-sm);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .new {
    flex: none;
    padding: 0 6px;
    border-radius: 5px;
    background: var(--selected);
    color: var(--accent);
    font-size: var(--fs-xs);
    font-weight: 600;
    line-height: 17px;
  }
  .meta {
    flex: none;
    color: var(--text-3);
    font-size: var(--fs-sm);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .pack {
    width: 58px;
  }
  .ns {
    width: 116px;
    color: var(--text-2);
  }
  .when {
    min-width: 46px;
    text-align: right;
  }
  /* A finding that needs no attention now: a dim mark, and room for
     "until 24 Dec" or "resolved 44m ago". */
  .past .when {
    min-width: 108px;
  }
  .past .toggle > :global(.mark) {
    opacity: 0.55;
  }
  .chev {
    color: var(--text-3);
    transition: transform 140ms var(--ease);
  }
  .open .chev {
    transform: rotate(90deg);
  }
  .again {
    margin-right: 12px;
    height: 24px;
    padding: 0 9px;
    font-size: var(--fs-sm);
  }

  /* The text starts below the title: 14 px, the mark, and the gap. */
  .body {
    display: flex;
    flex-direction: column;
    align-items: stretch;
    gap: 6px;
    padding: 0 16px 16px 42px;
  }
  p {
    margin: 0;
  }
  .detail {
    max-width: 86ch;
    color: var(--text-2);
    overflow-wrap: anywhere;
  }
  .quiet {
    color: var(--text-3);
    font-size: var(--fs-sm);
    overflow-wrap: anywhere;
  }
  h4 {
    margin: 8px 0 0;
    font-size: var(--fs-sm);
    font-weight: 600;
  }
  ul {
    margin: 0;
    padding: 0;
    list-style: none;
  }
  .evidence li {
    position: relative;
    max-width: 100ch;
    padding: 1px 0 1px 12px;
    color: var(--text-2);
    overflow-wrap: anywhere;
  }
  .evidence li::before {
    content: '';
    position: absolute;
    left: 1px;
    top: 9px;
    width: 4px;
    height: 4px;
    border-radius: 50%;
    background: var(--dim);
  }
  .objects li {
    display: flex;
    align-items: baseline;
    gap: 8px;
    min-width: 0;
    line-height: 22px;
  }
  .kind,
  .note {
    flex: none;
    color: var(--text-3);
    font-size: var(--fs-sm);
  }
  .note {
    flex: 0 1 auto;
    min-width: 40px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .objects .linkish,
  .nolink {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .more {
    align-self: flex-start;
    font-size: var(--fs-sm);
  }
  .fix {
    margin-top: 2px;
  }
  .fix > p {
    margin-top: 6px;
  }
  .fix-head {
    display: flex;
    margin-bottom: 6px;
    align-items: flex-end;
    justify-content: space-between;
    gap: 12px;
  }
  /* No line breaks in a command: a break after "--" is easy to read
     wrong. */
  .fix .code-block {
    white-space: pre;
  }
  .copy {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 22px;
    padding: 0 7px;
    border-radius: var(--r-sm);
    color: var(--text-2);
    font-size: var(--fs-sm);
    white-space: nowrap;
  }
  .copy:hover {
    background: var(--hover-2);
    color: var(--text);
  }
  .caution {
    display: flex;
    gap: 7px;
    color: var(--warn);
    font-size: var(--fs-sm);
  }
  .caution :global(.icon) {
    margin-top: 1px;
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    margin-top: 8px;
  }
  .body > :global(.form) {
    margin-top: 8px;
  }

  /* The list is a container (see InsightsPage). In a narrow list the title
     is more important than the pack and the namespace. */
  @container list (max-width: 720px) {
    .pack {
      display: none;
    }
    .ns {
      width: auto;
      max-width: 90px;
    }
  }
  @container list (max-width: 520px) {
    .ns {
      display: none;
    }
    .body {
      padding-left: 14px;
    }
  }
</style>
