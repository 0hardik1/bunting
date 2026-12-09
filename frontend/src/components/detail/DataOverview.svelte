<script lang="ts">
  import Icon from '../Icon.svelte'
  import { copyText } from '../../lib/api'
  import { bytes, decodeBase64 } from '../../lib/format'
  import { app } from '../../lib/state.svelte'

  let {
    ctx,
    obj,
    secret,
    reveal,
    onreveal,
  }: { ctx: string; obj: any; secret: boolean; reveal: boolean; onreveal: (v: boolean) => void } = $props()

  const MASK = '••••••••'
  let ns = $derived(obj.metadata?.namespace ?? '')
  let open = $state<Record<string, boolean>>({})

  interface Entry {
    key: string
    value: string
    size: number
    binary: boolean
  }

  let entries = $derived.by((): Entry[] => {
    const out: Entry[] = []
    if (secret) {
      for (const [k, v] of Object.entries((obj.data ?? {}) as Record<string, string>)) {
        // Until the unmasked copy arrives, the value is still the mask.
        if (!reveal || v === MASK) out.push({ key: k, value: '', size: -1, binary: false })
        else {
          const d = decodeBase64(v)
          out.push({ key: k, value: d.binary ? v : d.text, size: d.size, binary: d.binary })
        }
      }
    } else {
      for (const [k, v] of Object.entries((obj.data ?? {}) as Record<string, string>))
        out.push({ key: k, value: v, size: new TextEncoder().encode(v).length, binary: false })
      for (const [k, v] of Object.entries((obj.binaryData ?? {}) as Record<string, string>))
        out.push({ key: k, value: v, size: Math.floor((v.length * 3) / 4), binary: true })
    }
    return out.sort((a, b) => a.key.localeCompare(b.key))
  })

  let copied = $state('')
  function copy(e: Entry) {
    copyText(e.value)
    copied = e.key
    setTimeout(() => (copied = ''), 1200)
  }

  let saName = $derived(obj.metadata?.annotations?.['kubernetes.io/service-account.name'])
</script>

{#if secret}
  <section class="d-sec facts">
    <div class="fact"><span class="l">Type</span><span class="v mono">{obj.type ?? 'Opaque'}</span></div>
    <div class="fact"><span class="l">Keys</span><span class="v">{entries.length}</span></div>
    {#if saName}
      <div class="fact"><span class="l">Service account</span><span class="v"><button class="linkish" onclick={() => app.openObject(ctx, 'serviceaccounts', ns, saName)}>{saName}</button></span></div>
    {/if}
    {#if obj.immutable}<div class="fact"><span class="l">Immutable</span><span class="v">Yes</span></div>{/if}
  </section>
{:else if obj.immutable}
  <p class="muted">This ConfigMap is immutable.</p>
{/if}

<section class="d-sec">
  <h3>
    Data <span class="note">{entries.length} {entries.length === 1 ? 'key' : 'keys'}</span>
    {#if secret && entries.length}
      <button class="btn ghost reveal" class:on={reveal} onclick={() => onreveal(!reveal)}>
        <Icon name={reveal ? 'eye-off' : 'eye'} size={14} />{reveal ? 'Hide values' : 'Show values'}
      </button>
    {/if}
  </h3>
  {#if secret && !reveal}
    <p class="muted sm">Values are hidden. Base64 is an encoding, not encryption: anyone who can read this Secret can read its values.</p>
  {/if}
  {#if entries.length === 0}
    <p class="muted">No data.</p>
  {/if}
  <div class="entries">
    {#each entries as e (e.key)}
      {@const long = e.value.length > 400 || e.value.split('\n').length > 12}
      <div class="entry panel-box">
        <div class="e-head">
          <span class="e-key mono selectable">{e.key}</span>
          <span class="muted sm">{e.size >= 0 ? bytes(e.size) : ''}{e.binary ? ', binary (base64)' : ''}</span>
          <span class="sp"></span>
          {#if !(secret && (!reveal || e.size < 0))}
            {#if long}<button class="linkish sm" onclick={() => (open[e.key] = !open[e.key])}>{open[e.key] ? 'Collapse' : 'Expand'}</button>{/if}
            <button class="icon-btn" title="Copy value" onclick={() => copy(e)}><Icon name={copied === e.key ? 'check' : 'copy'} size={14} /></button>
          {/if}
        </div>
        {#if secret && (!reveal || e.size < 0)}
          <div class="masked mono">••••••••••••</div>
        {:else}
          <pre class="code-block val" class:clip={long && !open[e.key]}>{e.value}</pre>
        {/if}
      </div>
    {/each}
  </div>
</section>

<style>
  .sm {
    font-size: var(--fs-sm);
  }
  .reveal {
    margin-left: auto;
    height: 26px;
  }
  .entries {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .entry {
    padding: 8px 10px 10px 12px;
  }
  .e-head {
    display: flex;
    align-items: center;
    gap: 10px;
    margin-bottom: 6px;
  }
  .e-key {
    font-weight: 600;
    font-size: 12.5px;
  }
  .sp {
    flex: 1;
  }
  .val {
    max-height: none;
  }
  .val.clip {
    max-height: 220px;
    overflow: hidden;
    -webkit-mask-image: linear-gradient(180deg, #000 70%, transparent);
    mask-image: linear-gradient(180deg, #000 70%, transparent);
  }
  .masked {
    color: var(--text-3);
    letter-spacing: 0.1em;
  }
</style>
