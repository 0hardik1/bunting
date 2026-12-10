<script lang="ts">
  import Meta from './Meta.svelte'
  import Conditions from './Conditions.svelte'
  import Tree from './Tree.svelte'
  import NamespaceObjects from './NamespaceObjects.svelte'
  import PodOverview from './PodOverview.svelte'
  import WorkloadOverview from './WorkloadOverview.svelte'
  import NetOverview from './NetOverview.svelte'
  import DataOverview from './DataOverview.svelte'
  import NodeOverview from './NodeOverview.svelte'
  import RbacOverview from './RbacOverview.svelte'
  import EventsTable from '../EventsTable.svelte'
  import { app } from '../../lib/state.svelte'
  import type { Kind, Row } from '../../lib/types'

  let {
    ctx,
    kind,
    obj,
    row,
    reveal,
    onreveal,
    events,
  }: { ctx: string; kind: Kind; obj: any; row: Row; reveal: boolean; onreveal: (v: boolean) => void; events: Row[] } = $props()

  const WORKLOADS = ['deployments.apps', 'statefulsets.apps', 'daemonsets.apps', 'replicasets.apps', 'jobs.batch', 'cronjobs.batch', 'replicationcontrollers']
  const NET = ['services', 'ingresses.networking.k8s.io', 'networkpolicies.networking.k8s.io']
  const RBAC = [
    'roles.rbac.authorization.k8s.io',
    'clusterroles.rbac.authorization.k8s.io',
    'rolebindings.rbac.authorization.k8s.io',
    'clusterrolebindings.rbac.authorization.k8s.io',
    'serviceaccounts',
  ]
  const CRD = 'customresourcedefinitions.apiextensions.k8s.io'

  let k = $derived(kind.key)
  let generic = $derived(!['pods', 'configmaps', 'secrets', 'nodes', 'namespaces', 'events', CRD, ...WORKLOADS, ...NET, ...RBAC].includes(k))

  // Fields other than metadata, for the generic tree.
  let rest = $derived.by(() => {
    const o: Record<string, any> = {}
    for (const [key, v] of Object.entries(obj ?? {})) {
      if (key === 'metadata' || key === 'apiVersion' || key === 'kind') continue
      if (key === 'status' && v && typeof v === 'object') {
        const { conditions, ...s } = v as any
        if (Object.keys(s).length) o.status = s
        continue
      }
      o[key] = v
    }
    return o
  })

  let crdKey = $derived(k === CRD ? `${obj.spec?.names?.plural}.${obj.spec?.group}` : '')
  let recentWarnings = $derived(events.filter((e) => e.object?.type === 'Warning').slice(0, 5))
</script>

<Meta {ctx} {obj} managed={row.managed} />

{#if recentWarnings.length && k !== 'events'}
  <section class="d-sec warnbox">
    <h3 class="tone-warn">Warnings <span class="note">{recentWarnings.length} recent</span></h3>
    <EventsTable {ctx} rows={recentWarnings} showNamespace={false} showObject={false} compact />
  </section>
{/if}

{#if k === 'pods'}
  <PodOverview {ctx} {obj} />
{:else if WORKLOADS.includes(k)}
  <WorkloadOverview {ctx} {kind} {obj} />
{:else if NET.includes(k)}
  <NetOverview {ctx} {kind} {obj} />
{:else if k === 'configmaps' || k === 'secrets'}
  <DataOverview {ctx} {obj} secret={k === 'secrets'} {reveal} {onreveal} />
{:else if k === 'nodes'}
  <NodeOverview {ctx} {obj} />
{:else if RBAC.includes(k)}
  <RbacOverview {ctx} {kind} {obj} />
{:else if k === 'namespaces'}
  <section class="d-sec facts">
    <div class="fact"><span class="l">Status</span><span class="v tone-{obj.status?.phase === 'Active' ? 'ok' : 'warn'}">{obj.status?.phase}</span></div>
    {#each ['enforce', 'warn', 'audit'] as mode (mode)}
      {#if obj.metadata?.labels?.[`pod-security.kubernetes.io/${mode}`]}
        <div class="fact"><span class="l">Pod security ({mode})</span><span class="v">{obj.metadata.labels[`pod-security.kubernetes.io/${mode}`]}</span></div>
      {/if}
    {/each}
  </section>
  <NamespaceObjects {ctx} namespace={obj.metadata.name} />
{:else if k === CRD}
  <section class="d-sec facts">
    <div class="fact"><span class="l">Group</span><span class="v mono">{obj.spec?.group}</span></div>
    <div class="fact"><span class="l">Kind</span><span class="v">{obj.spec?.names?.kind}</span></div>
    <div class="fact"><span class="l">Scope</span><span class="v">{obj.spec?.scope}</span></div>
    <div class="fact"><span class="l">Short names</span><span class="v">{(obj.spec?.names?.shortNames ?? []).join(', ') || '–'}</span></div>
    <div class="fact">
      <span class="l">Versions</span>
      <span class="v labels">
        {#each obj.spec?.versions ?? [] as v (v.name)}
          <span class="badge {v.storage ? 'ok' : 'plain'}" title={v.storage ? 'Storage version' : v.served ? 'Served' : 'Not served'}>{v.name}{v.deprecated ? ' (deprecated)' : ''}</span>
        {/each}
      </span>
    </div>
  </section>
  {#if app.kind(ctx, crdKey)}
    <p><button class="btn" onclick={() => app.openList(ctx, crdKey)}>Show {obj.spec?.names?.kind} objects</button></p>
  {/if}
  <Conditions conditions={obj.status?.conditions ?? []} />
{:else if k === 'events'}
  <section class="d-sec facts">
    <div class="fact"><span class="l">Type</span><span class="v tone-{obj.type === 'Warning' ? 'warn' : ''}">{obj.type}</span></div>
    <div class="fact"><span class="l">Reason</span><span class="v">{obj.reason}</span></div>
    <div class="fact">
      <span class="l">Object</span>
      <span class="v"><button class="linkish" onclick={() => app.openRef(ctx, obj.involvedObject)}>{obj.involvedObject?.kind} {obj.involvedObject?.name}</button></span>
    </div>
    <div class="fact"><span class="l">Count</span><span class="v">{obj.series?.count ?? obj.count ?? 1}</span></div>
    <div class="fact"><span class="l">Source</span><span class="v">{obj.source?.component ?? obj.reportingComponent ?? '–'}</span></div>
  </section>
  <section class="d-sec"><h3>Message</h3><p class="selectable">{obj.message}</p></section>
{/if}

{#if generic}
  <Conditions conditions={obj.status?.conditions ?? []} />
  {#if Object.keys(rest).length}
    <section class="d-sec">
      <h3>Fields <span class="note">spec, status and data, without metadata</span></h3>
      <div class="panel-box tree-box"><Tree value={rest} /></div>
    </section>
  {/if}
{/if}

<style>
  .warnbox {
    padding: 12px 0 2px;
    border-radius: var(--r-lg);
    background: var(--warn-bg);
  }
  .warnbox h3 {
    padding: 0 16px;
  }
  .warnbox :global(.ev.warning) {
    background: none;
  }
  .tree-box {
    padding: 12px 14px;
  }
</style>
