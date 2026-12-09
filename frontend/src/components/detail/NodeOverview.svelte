<script lang="ts">
  import PodList from './PodList.svelte'
  import Conditions from './Conditions.svelte'
  import { bytes, cores, parseQuantity } from '../../lib/format'

  let { ctx, obj }: { ctx: string; obj: any } = $props()

  let spec = $derived(obj.spec ?? {})
  let st = $derived(obj.status ?? {})
  let ni = $derived(st.nodeInfo ?? {})
  let roles = $derived(
    Object.keys(obj.metadata?.labels ?? {})
      .filter((l) => l.startsWith('node-role.kubernetes.io/'))
      .map((l) => l.slice('node-role.kubernetes.io/'.length)),
  )
  let addr = (t: string) => (st.addresses ?? []).find((a: any) => a.type === t)?.address

  function fmt(res: string, v: string | undefined): string {
    if (!v) return '–'
    if (res === 'cpu') return cores(parseQuantity(v))
    if (res === 'memory' || res === 'ephemeral-storage' || res.startsWith('hugepages')) return bytes(parseQuantity(v))
    return v
  }
  let resources = $derived(Object.keys(st.capacity ?? {}).sort((a, b) => (a === 'cpu' ? -1 : b === 'cpu' ? 1 : a.localeCompare(b))))
</script>

<section class="d-sec facts">
  <div class="fact"><span class="l">Roles</span><span class="v">{roles.join(', ') || 'worker'}</span></div>
  <div class="fact"><span class="l">Internal IP</span><span class="v mono selectable">{addr('InternalIP') ?? '–'}</span></div>
  {#if addr('ExternalIP')}<div class="fact"><span class="l">External IP</span><span class="v mono selectable">{addr('ExternalIP')}</span></div>{/if}
  <div class="fact"><span class="l">Kubelet</span><span class="v">{ni.kubeletVersion ?? '–'}</span></div>
  <div class="fact"><span class="l">Container runtime</span><span class="v">{ni.containerRuntimeVersion ?? '–'}</span></div>
  <div class="fact"><span class="l">OS</span><span class="v">{ni.osImage ?? '–'}</span></div>
  <div class="fact"><span class="l">Kernel</span><span class="v">{ni.kernelVersion ?? '–'}</span></div>
  <div class="fact"><span class="l">Architecture</span><span class="v">{ni.architecture ?? '–'}</span></div>
  {#if spec.podCIDR}<div class="fact"><span class="l">Pod CIDR</span><span class="v mono">{spec.podCIDR}</span></div>{/if}
  {#if spec.providerID}<div class="fact"><span class="l">Provider ID</span><span class="v mono sm">{spec.providerID}</span></div>{/if}
  {#if spec.unschedulable}<div class="fact"><span class="l">Scheduling</span><span class="v tone-warn">Cordoned: no new pods</span></div>{/if}
</section>

<section class="d-sec">
  <h3>Resources <span class="note">allocatable is what pods can request after system reservations</span></h3>
  <table class="mtable">
    <thead><tr><th>Resource</th><th>Capacity</th><th>Allocatable</th></tr></thead>
    <tbody>
      {#each resources as r (r)}
        <tr><td>{r}</td><td class="num">{fmt(r, st.capacity?.[r])}</td><td class="num">{fmt(r, st.allocatable?.[r])}</td></tr>
      {/each}
    </tbody>
  </table>
</section>

{#if spec.taints?.length}
  <section class="d-sec">
    <h3>Taints <span class="note">pods need a matching toleration to run here</span></h3>
    <div class="labels">
      {#each spec.taints as t, i (i)}<span class="lchip">{t.key}{t.value ? `=${t.value}` : ''}:{t.effect}</span>{/each}
    </div>
  </section>
{/if}

<Conditions conditions={st.conditions ?? []} title="Conditions" />

<PodList {ctx} fieldSelector="spec.nodeName={obj.metadata.name}" title="Pods on this node" showNode={false} />

<style>
  .sm {
    font-size: var(--fs-sm);
  }
</style>
