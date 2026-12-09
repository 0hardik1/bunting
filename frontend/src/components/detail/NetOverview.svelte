<script lang="ts">
  import PodList from './PodList.svelte'
  import Conditions from './Conditions.svelte'
  import { selectorString } from '../../lib/format'
  import { app } from '../../lib/state.svelte'
  import type { Kind } from '../../lib/types'

  let { ctx, kind, obj }: { ctx: string; kind: Kind; obj: any } = $props()

  let spec = $derived(obj.spec ?? {})
  let st = $derived(obj.status ?? {})
  let ns = $derived(obj.metadata?.namespace ?? '')

  function selText(sel: any): string {
    const s = selectorString(sel)
    return s || 'all'
  }

  // NetworkPolicy peers as short sentences.
  function peer(p: any): string {
    if (p.ipBlock) return `IP range ${p.ipBlock.cidr}${p.ipBlock.except?.length ? ` except ${p.ipBlock.except.join(', ')}` : ''}`
    const pods = p.podSelector ? (selectorString(p.podSelector) ? `pods with ${selectorString(p.podSelector)}` : 'all pods') : ''
    const nss = p.namespaceSelector
      ? selectorString(p.namespaceSelector)
        ? `namespaces with ${selectorString(p.namespaceSelector)}`
        : 'all namespaces'
      : ''
    if (pods && nss) return `${pods} in ${nss}`
    if (pods) return `${pods} in this namespace`
    return nss
  }

  function ports(ps: any[] | undefined): string {
    if (!ps?.length) return 'all ports'
    return ps.map((p) => `${p.protocol ?? 'TCP'} ${p.port ?? 'any'}${p.endPort ? `-${p.endPort}` : ''}`).join(', ')
  }

  let types = $derived<string[]>(spec.policyTypes ?? (spec.egress ? ['Ingress', 'Egress'] : ['Ingress']))
</script>

{#if kind.key === 'services'}
  <section class="d-sec facts">
    <div class="fact"><span class="l">Type</span><span class="v">{spec.type ?? 'ClusterIP'}</span></div>
    <div class="fact"><span class="l">Cluster IP</span><span class="v mono selectable">{(spec.clusterIPs ?? [spec.clusterIP]).join(', ')}</span></div>
    {#if spec.type === 'ExternalName'}<div class="fact"><span class="l">External name</span><span class="v mono">{spec.externalName}</span></div>{/if}
    {#if st.loadBalancer?.ingress?.length}
      <div class="fact"><span class="l">Load balancer</span><span class="v mono selectable">{st.loadBalancer.ingress.map((i: any) => i.ip ?? i.hostname).join(', ')}</span></div>
    {:else if spec.type === 'LoadBalancer'}
      <div class="fact"><span class="l">Load balancer</span><span class="v tone-warn">Pending</span></div>
    {/if}
    {#if spec.externalIPs?.length}<div class="fact"><span class="l">External IPs</span><span class="v mono">{spec.externalIPs.join(', ')}</span></div>{/if}
    <div class="fact"><span class="l">Session affinity</span><span class="v">{spec.sessionAffinity ?? 'None'}</span></div>
    {#if spec.internalTrafficPolicy}<div class="fact"><span class="l">Internal traffic</span><span class="v">{spec.internalTrafficPolicy}</span></div>{/if}
    <div class="fact"><span class="l">DNS name</span><span class="v mono selectable sm">{obj.metadata.name}.{ns}.svc</span></div>
  </section>

  {#if spec.ports?.length}
    <section class="d-sec">
      <h3>Ports</h3>
      <table class="mtable">
        <thead><tr><th>Name</th><th>Port</th><th>Target port</th>{#if spec.ports.some((p: any) => p.nodePort)}<th>Node port</th>{/if}<th>Protocol</th></tr></thead>
        <tbody>
          {#each spec.ports as p, i (i)}
            <tr>
              <td>{p.name ?? '–'}</td>
              <td class="num">{p.port}</td>
              <td class="num">{p.targetPort ?? p.port}</td>
              {#if spec.ports.some((x: any) => x.nodePort)}<td class="num">{p.nodePort ?? '–'}</td>{/if}
              <td class="muted">{p.protocol ?? 'TCP'}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    </section>
  {/if}

  {#if spec.selector && Object.keys(spec.selector).length}
    <section class="d-sec">
      <h3>Selector</h3>
      <span class="labels">{#each Object.entries(spec.selector) as [k, v] (k)}<span class="lchip"><span class="k">{k}</span>{v}</span>{/each}</span>
    </section>
    <PodList
      {ctx}
      namespace={ns}
      labelSelector={Object.entries(spec.selector).map(([k, v]) => `${k}=${v}`).join(',')}
      title="Pods behind this service"
      note="Only ready pods get traffic" />
  {:else if spec.type !== 'ExternalName'}
    <p class="muted">This service has no selector. Its endpoints are set by hand or by a controller. The API server service <span class="mono">kubernetes</span> is an example.</p>
  {/if}
{:else if kind.key === 'ingresses.networking.k8s.io'}
  <section class="d-sec facts">
    <div class="fact"><span class="l">Class</span><span class="v">{spec.ingressClassName ?? obj.metadata?.annotations?.['kubernetes.io/ingress.class'] ?? 'Default'}</span></div>
    <div class="fact"><span class="l">Address</span><span class="v mono">{(st.loadBalancer?.ingress ?? []).map((i: any) => i.ip ?? i.hostname).join(', ') || '–'}</span></div>
    {#if spec.defaultBackend?.service}
      <div class="fact"><span class="l">Default backend</span><span class="v"><button class="linkish" onclick={() => app.openObject(ctx, 'services', ns, spec.defaultBackend.service.name)}>{spec.defaultBackend.service.name}</button></span></div>
    {/if}
  </section>
  <section class="d-sec">
    <h3>Rules</h3>
    <table class="mtable">
      <thead><tr><th>Host</th><th>Path</th><th>Path type</th><th>Service</th><th>Port</th></tr></thead>
      <tbody>
        {#each spec.rules ?? [] as r, i (i)}
          {#each r.http?.paths ?? [] as p, j (j)}
            <tr>
              <td class="mono sm">{r.host ?? '*'}</td>
              <td class="mono sm">{p.path ?? '/'}</td>
              <td class="muted">{p.pathType}</td>
              <td>{#if p.backend?.service}<button class="linkish" onclick={() => app.openObject(ctx, 'services', ns, p.backend.service.name)}>{p.backend.service.name}</button>{:else}{p.backend?.resource?.kind ?? ''}{/if}</td>
              <td class="num">{p.backend?.service?.port?.number ?? p.backend?.service?.port?.name ?? ''}</td>
            </tr>
          {/each}
        {/each}
      </tbody>
    </table>
  </section>
  {#if spec.tls?.length}
    <section class="d-sec">
      <h3>TLS</h3>
      {#each spec.tls as t, i (i)}
        <p>
          {(t.hosts ?? []).join(', ') || 'All hosts'} with
          {#if t.secretName}<button class="linkish" onclick={() => app.openObject(ctx, 'secrets', ns, t.secretName)}>Secret {t.secretName}</button>{:else}the default certificate{/if}
        </p>
      {/each}
    </section>
  {/if}
{:else}
  <section class="d-sec facts">
    <div class="fact"><span class="l">Applies to</span><span class="v">{selectorString(spec.podSelector) ? `Pods with ${selectorString(spec.podSelector)}` : 'All pods in this namespace'}</span></div>
    <div class="fact"><span class="l">Policy types</span><span class="v">{types.join(', ')}</span></div>
  </section>
  {#each ['Ingress', 'Egress'] as dir (dir)}
    {#if types.includes(dir)}
      {@const rules = dir === 'Ingress' ? spec.ingress : spec.egress}
      <section class="d-sec">
        <h3>{dir === 'Ingress' ? 'Incoming traffic' : 'Outgoing traffic'}</h3>
        {#if !rules?.length}
          <p class="deny">All {dir === 'Ingress' ? 'incoming' : 'outgoing'} traffic to the selected pods is blocked, unless another policy allows it.</p>
        {:else}
          <ol class="rules">
            {#each rules as r, i (i)}
              {@const peers = (dir === 'Ingress' ? r.from : r.to) ?? []}
              <li>
                Allow {dir === 'Ingress' ? 'from' : 'to'}
                {#if peers.length === 0}<strong>everywhere</strong>{:else}{#each peers as p, j (j)}{j ? ', or ' : ''}<strong>{peer(p)}</strong>{/each}{/if}
                on <strong>{ports(r.ports)}</strong>.
              </li>
            {/each}
          </ol>
        {/if}
      </section>
    {/if}
  {/each}
  <PodList {ctx} namespace={ns} labelSelector={selectorString(spec.podSelector)} title="Selected pods" />
  <p class="muted sm">Network policies need a CNI plugin that enforces them. Without one, they have no effect. The kindnet plugin of older kind versions does not enforce them.</p>
{/if}

<Conditions conditions={st.conditions ?? []} />

<style>
  .sm {
    font-size: var(--fs-sm);
  }
  .deny {
    padding: 10px 12px;
    border-radius: var(--r-md);
    background: var(--err-bg);
    color: var(--text);
  }
  .rules {
    margin: 0;
    padding-left: 20px;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .rules strong {
    font-weight: 560;
  }
</style>
