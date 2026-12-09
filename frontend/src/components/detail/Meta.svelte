<script lang="ts">
  import Icon from '../Icon.svelte'
  import { age, localTime } from '../../lib/format'
  import { app } from '../../lib/state.svelte'

  let { ctx, obj }: { ctx: string; obj: any } = $props()

  let md = $derived(obj.metadata ?? {})
  let labels = $derived(Object.entries((md.labels ?? {}) as Record<string, string>))
  let annotations = $derived(Object.entries((md.annotations ?? {}) as Record<string, string>))
  let showAnn = $state(false)
</script>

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
      <span class="l">Labels</span>
      {#if labels.length}
        <span class="v labels">{#each labels as [k, v] (k)}<span class="lchip"><span class="k">{k}</span>{v}</span>{/each}</span>
      {:else}<span class="v muted">None</span>{/if}
    </div>
    <div class="fact">
      <span class="l">Annotations</span>
      {#if annotations.length}
        <button class="linkish small" onclick={() => (showAnn = !showAnn)}>
          {showAnn ? 'Hide' : 'Show'} {annotations.length} {annotations.length === 1 ? 'annotation' : 'annotations'}
        </button>
        {#if showAnn}
          <div class="ann">
            {#each annotations as [k, v] (k)}
              <div class="a-row">
                <span class="a-k mono selectable">{k}</span>
                <span class="a-v mono selectable">{v.length > 600 ? v.slice(0, 600) + '…' : v}</span>
              </div>
            {/each}
          </div>
        {/if}
      {:else}<span class="v muted">None</span>{/if}
    </div>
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
  .ann {
    display: flex;
    flex-direction: column;
    gap: 8px;
    margin-top: 8px;
  }
  .a-row {
    display: flex;
    flex-direction: column;
  }
  .a-k {
    color: var(--text-2);
    font-size: 11.5px;
  }
  .a-v {
    font-size: 11.5px;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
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
