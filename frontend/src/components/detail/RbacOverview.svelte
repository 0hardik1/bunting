<script lang="ts">
  import PodList from './PodList.svelte'
  import Rules from './Rules.svelte'
  import { acquire, release, type LiveTable } from '../../lib/livetable.svelte'
  import { selectorString } from '../../lib/format'
  import { app } from '../../lib/state.svelte'
  import type { Kind } from '../../lib/types'

  let { ctx, kind, obj }: { ctx: string; kind: Kind; obj: any } = $props()

  const RB = 'rolebindings.rbac.authorization.k8s.io'
  const CRB = 'clusterrolebindings.rbac.authorization.k8s.io'
  const ROLE = 'roles.rbac.authorization.k8s.io'
  const CROLE = 'clusterroles.rbac.authorization.k8s.io'

  let ns = $derived(obj.metadata?.namespace ?? '')
  let name = $derived(obj.metadata?.name ?? '')
  let isRole = $derived(kind.key === ROLE || kind.key === CROLE)
  let isBinding = $derived(kind.key === RB || kind.key === CRB)
  let isSA = $derived(kind.key === 'serviceaccounts')

  // Bindings are needed to answer "who has this role" and "what can this
  // service account do".
  let rbs = $state<LiveTable | null>(null)
  let crbs = $state<LiveTable | null>(null)
  $effect(() => {
    if (!(isRole || isSA)) return
    const a = acquire({ context: ctx, key: RB, includeObject: true })
    const b = acquire({ context: ctx, key: CRB, includeObject: true })
    rbs = a
    crbs = b
    return () => {
      release(a)
      release(b)
    }
  })

  interface BindingRef {
    key: string
    kind: string
    ns: string
    name: string
    roleKind: string
    roleName: string
    subjects: any[]
  }

  let allBindings = $derived.by((): BindingRef[] => {
    const out: BindingRef[] = []
    for (const [t, key, k] of [
      [rbs, RB, 'RoleBinding'],
      [crbs, CRB, 'ClusterRoleBinding'],
    ] as [LiveTable | null, string, string][]) {
      for (const r of t?.rows ?? []) {
        const o = r.object
        if (!o) continue
        out.push({ key, kind: k, ns: r.namespace, name: r.name, roleKind: o.roleRef?.kind, roleName: o.roleRef?.name, subjects: o.subjects ?? [] })
      }
    }
    return out
  })

  let usedBy = $derived(
    isRole
      ? allBindings.filter(
          (b) => b.roleKind === obj.kind && b.roleName === name && (obj.kind === 'ClusterRole' || b.ns === ns),
        )
      : [],
  )

  let saBindings = $derived(
    isSA
      ? allBindings.filter((b) =>
          b.subjects.some(
            (s) =>
              (s.kind === 'ServiceAccount' && s.name === name && (s.namespace ?? b.ns) === ns) ||
              (s.kind === 'Group' && (s.name === 'system:serviceaccounts' || s.name === `system:serviceaccounts:${ns}`)),
          ),
        )
      : [],
  )

  // For a binding: read the role it grants, to show its rules here.
  let roleTable = $state<LiveTable | null>(null)
  $effect(() => {
    if (!isBinding || !obj.roleRef) return
    const key = obj.roleRef.kind === 'ClusterRole' ? CROLE : ROLE
    const t = acquire({
      context: ctx,
      key,
      namespace: key === ROLE ? ns : '',
      fieldSelector: `metadata.name=${obj.roleRef.name}`,
      includeObject: true,
    })
    roleTable = t
    return () => release(t)
  })
  let role = $derived(roleTable?.rows[0]?.object)

  function openSubject(s: any, fallbackNs: string) {
    if (s.kind === 'ServiceAccount') app.openObject(ctx, 'serviceaccounts', s.namespace ?? fallbackNs, s.name)
  }

  function openRole(kindName: string, roleName: string, bindingNs: string) {
    if (kindName === 'ClusterRole') app.openObject(ctx, CROLE, '', roleName)
    else app.openObject(ctx, ROLE, bindingNs, roleName)
  }
</script>

{#if isRole}
  {#if obj.aggregationRule}
    <section class="d-sec">
      <h3>Aggregation <span class="note">this role collects the rules of other ClusterRoles</span></h3>
      <div class="labels">
        {#each obj.aggregationRule.clusterRoleSelectors ?? [] as s, i (i)}<span class="lchip">{selectorString(s)}</span>{/each}
      </div>
    </section>
  {/if}
  <Rules rules={obj.rules ?? []} />
  <section class="d-sec">
    <h3>Bound to <span class="note">{usedBy.length} {usedBy.length === 1 ? 'binding' : 'bindings'}</span></h3>
    {#if !rbs?.loaded}<div class="spinner"></div>
    {:else if usedBy.length === 0}<p class="muted">No binding uses this role, so it gives nobody any permission.</p>
    {:else}
      <table class="mtable">
        <thead><tr><th>Binding</th><th>Scope</th><th>Subjects</th></tr></thead>
        <tbody>
          {#each usedBy as b (b.key + b.ns + b.name)}
            <tr>
              <td><button class="linkish" onclick={() => app.openObject(ctx, b.key, b.ns, b.name)}>{b.name}</button></td>
              <td class="muted">{b.kind === 'ClusterRoleBinding' ? 'All namespaces' : `Namespace ${b.ns}`}</td>
              <td>{#each b.subjects as s, i (i)}{i ? ', ' : ''}<span class="muted">{s.kind}</span> {s.namespace ? `${s.namespace}/` : ''}{s.name}{/each}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    {/if}
  </section>
{:else if isBinding}
  <section class="d-sec facts">
    <div class="fact">
      <span class="l">Grants</span>
      <span class="v"><button class="linkish" onclick={() => openRole(obj.roleRef.kind, obj.roleRef.name, ns)}>{obj.roleRef.kind} {obj.roleRef.name}</button></span>
    </div>
    <div class="fact">
      <span class="l">Scope</span>
      <span class="v">{kind.key === CRB ? 'All namespaces and cluster-scoped resources' : `Only namespace ${ns}`}</span>
    </div>
  </section>
  <section class="d-sec">
    <h3>Subjects <span class="note">who gets the permissions</span></h3>
    <table class="mtable">
      <thead><tr><th>Kind</th><th>Name</th><th>Namespace</th></tr></thead>
      <tbody>
        {#each obj.subjects ?? [] as s, i (i)}
          <tr>
            <td class="muted">{s.kind}</td>
            <td>{#if s.kind === 'ServiceAccount'}<button class="linkish" onclick={() => openSubject(s, ns)}>{s.name}</button>{:else}{s.name}{/if}</td>
            <td class="muted">{s.namespace ?? (s.kind === 'ServiceAccount' ? ns : '–')}</td>
          </tr>
        {:else}
          <tr><td colspan="3" class="muted">No subjects.</td></tr>
        {/each}
      </tbody>
    </table>
  </section>
  {#if role}
    <Rules rules={role.rules ?? []} title="Permissions from {obj.roleRef.kind} {obj.roleRef.name}" />
  {:else if roleTable?.loaded}
    <p class="tone-warn">The {obj.roleRef.kind} {obj.roleRef.name} does not exist. This binding grants nothing until it exists.</p>
  {/if}
{:else if isSA}
  <section class="d-sec facts">
    <div class="fact"><span class="l">Token mounted in pods</span><span class="v">{obj.automountServiceAccountToken === false ? 'No' : 'Yes, by default'}</span></div>
    <div class="fact"><span class="l">Username in RBAC</span><span class="v mono selectable sm">system:serviceaccount:{ns}:{name}</span></div>
    {#if obj.secrets?.length}
      <div class="fact"><span class="l">Secrets</span><span class="v">{#each obj.secrets as s (s.name)}<button class="linkish" onclick={() => app.openObject(ctx, 'secrets', ns, s.name)}>{s.name}</button> {/each}</span></div>
    {/if}
    {#if obj.imagePullSecrets?.length}
      <div class="fact"><span class="l">Image pull secrets</span><span class="v">{#each obj.imagePullSecrets as s (s.name)}<button class="linkish" onclick={() => app.openObject(ctx, 'secrets', ns, s.name)}>{s.name}</button> {/each}</span></div>
    {/if}
  </section>
  <section class="d-sec">
    <h3>Permissions <span class="note">bindings that name this service account or its groups</span></h3>
    {#if !rbs?.loaded}<div class="spinner"></div>
    {:else if saBindings.length === 0}<p class="muted">No binding names this service account. It has only the permissions that all authenticated users have.</p>
    {:else}
      <table class="mtable">
        <thead><tr><th>Binding</th><th>Role</th><th>Scope</th></tr></thead>
        <tbody>
          {#each saBindings as b (b.key + b.ns + b.name)}
            <tr>
              <td><button class="linkish" onclick={() => app.openObject(ctx, b.key, b.ns, b.name)}>{b.kind} {b.name}</button></td>
              <td><button class="linkish" onclick={() => openRole(b.roleKind, b.roleName, b.ns)}>{b.roleKind} {b.roleName}</button></td>
              <td class="muted">{b.kind === 'ClusterRoleBinding' ? 'All namespaces' : `Namespace ${b.ns}`}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    {/if}
  </section>
  <PodList {ctx} namespace={ns} fieldSelector="spec.serviceAccountName={name}" title="Pods that use this service account" />
{/if}

<style>
  .sm {
    font-size: var(--fs-sm);
  }
</style>
