<script lang="ts">
  import PodList from './PodList.svelte'
  import Conditions from './Conditions.svelte'
  import { acquire, release, type LiveTable } from '../../lib/livetable.svelte'
  import { age, duration, selectorString } from '../../lib/format'
  import { app } from '../../lib/state.svelte'
  import type { Kind } from '../../lib/types'

  let { ctx, kind, obj }: { ctx: string; kind: Kind; obj: any } = $props()

  let spec = $derived(obj.spec ?? {})
  let st = $derived(obj.status ?? {})
  let ns = $derived(obj.metadata?.namespace ?? '')
  let uid = $derived(obj.metadata?.uid ?? '')
  let tmpl = $derived(kind.key === 'cronjobs.batch' ? spec.jobTemplate?.spec?.template?.spec : spec.template?.spec)
  let selector = $derived(selectorString(spec.selector))

  // Children: ReplicaSets of a Deployment, Jobs of a CronJob.
  let childKey = $derived(kind.key === 'deployments.apps' ? 'replicasets.apps' : kind.key === 'cronjobs.batch' ? 'jobs.batch' : '')
  let children = $state<LiveTable | null>(null)
  $effect(() => {
    if (!childKey) return
    // The ReplicaSets of a Deployment always have the labels of its
    // selector. With the selector, the API server sends only these, and not
    // all ReplicaSets of the namespace with their full objects. The owner
    // check below stays, because other ReplicaSets can have the same labels.
    const labelSelector = kind.key === 'deployments.apps' && selector ? selector : undefined
    const t = acquire({ context: ctx, key: childKey, namespace: ns, includeObject: true, labelSelector })
    children = t
    return () => release(t)
  })
  let owned = $derived(
    (children?.rows ?? [])
      .filter((r) => r.owners?.some((o) => o.uid === uid))
      .sort((a, b) => Date.parse(b.created) - Date.parse(a.created)),
  )

  function replicaLine(): { label: string; value: string; tone: string }[] {
    const k = kind.key
    if (k === 'daemonsets.apps') {
      return [
        { label: 'Desired', value: String(st.desiredNumberScheduled ?? 0), tone: '' },
        { label: 'Ready', value: String(st.numberReady ?? 0), tone: st.numberReady === st.desiredNumberScheduled ? 'ok' : 'warn' },
        { label: 'Up to date', value: String(st.updatedNumberScheduled ?? 0), tone: '' },
        { label: 'Available', value: String(st.numberAvailable ?? 0), tone: '' },
        { label: 'Misscheduled', value: String(st.numberMisscheduled ?? 0), tone: st.numberMisscheduled ? 'warn' : '' },
      ]
    }
    if (k === 'jobs.batch') {
      return [
        { label: 'Completions', value: `${st.succeeded ?? 0} / ${spec.completions ?? 1}`, tone: (st.succeeded ?? 0) >= (spec.completions ?? 1) ? 'ok' : '' },
        { label: 'Active', value: String(st.active ?? 0), tone: '' },
        { label: 'Failed', value: String(st.failed ?? 0), tone: st.failed ? 'err' : '' },
        { label: 'Parallelism', value: String(spec.parallelism ?? 1), tone: '' },
        { label: 'Retries allowed', value: String(spec.backoffLimit ?? 6), tone: '' },
      ]
    }
    if (k === 'cronjobs.batch') return []
    const desired = spec.replicas ?? 1
    const ready = st.readyReplicas ?? 0
    return [
      { label: 'Desired', value: String(desired), tone: '' },
      { label: 'Ready', value: String(ready), tone: ready === desired ? 'ok' : ready === 0 && desired > 0 ? 'err' : 'warn' },
      ...(k !== 'replicasets.apps' && k !== 'replicationcontrollers'
        ? [{ label: 'Up to date', value: String(st.updatedReplicas ?? 0), tone: '' }]
        : []),
      { label: 'Available', value: String(st.availableReplicas ?? 0), tone: '' },
    ]
  }

  function strategy(): string {
    const s = spec.strategy ?? spec.updateStrategy
    if (!s) return ''
    if (s.type === 'RollingUpdate' && s.rollingUpdate) {
      const r = s.rollingUpdate
      const parts = []
      if (r.maxUnavailable !== undefined) parts.push(`max unavailable ${r.maxUnavailable}`)
      if (r.maxSurge !== undefined) parts.push(`max surge ${r.maxSurge}`)
      if (r.partition) parts.push(`partition ${r.partition}`)
      return `Rolling update${parts.length ? `: ${parts.join(', ')}` : ''}`
    }
    return s.type
  }

  // A short English reading of common cron schedules.
  function cronText(s: string): string {
    const m: Record<string, string> = {
      '* * * * *': 'every minute',
      '@hourly': 'every hour',
      '@daily': 'every day at midnight',
      '@midnight': 'every day at midnight',
      '@weekly': 'every Sunday at midnight',
      '@monthly': 'on the first day of each month',
      '@yearly': 'once a year',
    }
    if (m[s]) return m[s]
    const p = s.split(/\s+/)
    if (p.length === 5) {
      const [mi, h, dom, mon, dow] = p
      if (/^\*\/\d+$/.test(mi) && h === '*' && dom === '*' && mon === '*' && dow === '*') return `every ${mi.slice(2)} minutes`
      if (/^\d+$/.test(mi) && h === '*' && dom === '*' && mon === '*' && dow === '*') return `at minute ${mi} of every hour`
      if (/^\d+$/.test(mi) && /^\d+$/.test(h) && dom === '*' && mon === '*' && dow === '*')
        return `every day at ${h.padStart(2, '0')}:${mi.padStart(2, '0')}`
    }
    return ''
  }

  let jobDuration = $derived(
    kind.key === 'jobs.batch' && st.startTime
      ? duration(((st.completionTime ? Date.parse(st.completionTime) : app.now) - Date.parse(st.startTime)) / 1000)
      : '',
  )
</script>

{#if replicaLine().length}
  <section class="d-sec">
    <div class="reps">
      {#each replicaLine() as r (r.label)}
        <div class="rep">
          <span class="rv num tone-{r.tone}">{r.value}</span>
          <span class="rl">{r.label}</span>
        </div>
      {/each}
    </div>
  </section>
{/if}

<section class="d-sec facts">
  {#if kind.key === 'cronjobs.batch'}
    <div class="fact"><span class="l">Schedule</span><span class="v"><span class="mono">{spec.schedule}</span>{#if cronText(spec.schedule)}<br /><span class="muted">{cronText(spec.schedule)}</span>{/if}</span></div>
    {#if spec.timeZone}<div class="fact"><span class="l">Time zone</span><span class="v">{spec.timeZone}</span></div>{/if}
    <div class="fact"><span class="l">Suspended</span><span class="v tone-{spec.suspend ? 'warn' : ''}">{spec.suspend ? 'Yes' : 'No'}</span></div>
    <div class="fact"><span class="l">Last schedule</span><span class="v">{st.lastScheduleTime ? `${age(st.lastScheduleTime, app.now)} ago` : 'Never'}</span></div>
    <div class="fact"><span class="l">Last success</span><span class="v">{st.lastSuccessfulTime ? `${age(st.lastSuccessfulTime, app.now)} ago` : 'Never'}</span></div>
    <div class="fact"><span class="l">Concurrency</span><span class="v">{spec.concurrencyPolicy ?? 'Allow'}</span></div>
    <div class="fact"><span class="l">Active jobs</span><span class="v">{st.active?.length ?? 0}</span></div>
  {/if}
  {#if strategy()}<div class="fact"><span class="l">Update strategy</span><span class="v">{strategy()}</span></div>{/if}
  {#if kind.key === 'statefulsets.apps'}
    <div class="fact"><span class="l">Service</span><span class="v">{#if spec.serviceName}<button class="linkish" onclick={() => app.openObject(ctx, 'services', ns, spec.serviceName)}>{spec.serviceName}</button>{:else}–{/if}</span></div>
    <div class="fact"><span class="l">Pod management</span><span class="v">{spec.podManagementPolicy ?? 'OrderedReady'}</span></div>
  {/if}
  {#if kind.key === 'deployments.apps'}
    <div class="fact"><span class="l">Revision</span><span class="v">{obj.metadata?.annotations?.['deployment.kubernetes.io/revision'] ?? '–'}</span></div>
    {#if spec.paused}<div class="fact"><span class="l">Rollout</span><span class="v tone-warn">Paused</span></div>{/if}
  {/if}
  {#if jobDuration}<div class="fact"><span class="l">Duration</span><span class="v">{jobDuration}{st.completionTime ? '' : ' so far'}</span></div>{/if}
  {#if spec.selector?.matchLabels || spec.selector?.matchExpressions}
    <div class="fact wide">
      <span class="l">Selector</span>
      <span class="v labels">{#each Object.entries(spec.selector.matchLabels ?? {}) as [k, v] (k)}<span class="lchip"><span class="k">{k}</span>{v}</span>{/each}
        {#each spec.selector.matchExpressions ?? [] as e, i (i)}<span class="lchip">{e.key} {e.operator} {(e.values ?? []).join(',')}</span>{/each}</span>
    </div>
  {/if}
</section>

{#if tmpl}
  <section class="d-sec">
    <h3>Pod template</h3>
    <table class="mtable">
      <thead><tr><th>Container</th><th>Image</th><th>Ports</th><th>Requests</th><th>Limits</th></tr></thead>
      <tbody>
        {#each [...(tmpl.initContainers ?? []), ...(tmpl.containers ?? [])] as c (c.name)}
          <tr>
            <td>{c.name}</td>
            <td class="mono selectable sm">{c.image}</td>
            <td class="muted">{(c.ports ?? []).map((p: any) => `${p.containerPort}/${p.protocol ?? 'TCP'}`).join(', ') || '–'}</td>
            <td class="muted">{c.resources?.requests ? Object.entries(c.resources.requests).map(([k, v]) => `${k} ${v}`).join(', ') : '–'}</td>
            <td class="muted">{c.resources?.limits ? Object.entries(c.resources.limits).map(([k, v]) => `${k} ${v}`).join(', ') : '–'}</td>
          </tr>
        {/each}
      </tbody>
    </table>
    <p class="muted sm">Service account: <button class="linkish" onclick={() => app.openObject(ctx, 'serviceaccounts', ns, tmpl.serviceAccountName ?? 'default')}>{tmpl.serviceAccountName ?? 'default'}</button></p>
  </section>
{/if}

{#if childKey}
  <section class="d-sec">
    <h3>{kind.key === 'deployments.apps' ? 'ReplicaSets' : 'Jobs'} <span class="note">{owned.length}</span></h3>
    {#if !children?.loaded}<div class="spinner"></div>
    {:else if owned.length === 0}<p class="muted">None.</p>
    {:else}
      <table class="mtable">
        <thead>
          <tr>
            <th>Name</th>
            {#if kind.key === 'deployments.apps'}<th>Revision</th><th>Ready</th>{:else}<th>Status</th><th>Completions</th>{/if}
            <th>Age</th>
          </tr>
        </thead>
        <tbody>
          {#each owned.slice(0, 30) as r (r.uid)}
            {@const o = r.object}
            <tr class="click" onclick={() => app.openObject(ctx, childKey, r.namespace, r.name)}>
              <td><span class="linkish">{r.name}</span></td>
              {#if kind.key === 'deployments.apps'}
                <td class="muted">{o?.metadata?.annotations?.['deployment.kubernetes.io/revision'] ?? ''}</td>
                <td class="num">{o?.status?.readyReplicas ?? 0} / {o?.spec?.replicas ?? 0}</td>
              {:else}
                {@const failed = (o?.status?.conditions ?? []).some((c: any) => c.type === 'Failed' && c.status === 'True')}
                {@const done = (o?.status?.conditions ?? []).some((c: any) => c.type === 'Complete' && c.status === 'True')}
                <!-- The rows of this table have no dot, so the word shows the
                     health. The tone is on a span: a healthy word in a table
                     cell is quiet, see td.tone-ok in app.css. -->
                <td><span class="tone-{failed ? 'err' : done ? 'ok' : 'warn'}">{failed ? 'Failed' : done ? 'Complete' : 'Running'}</span></td>
                <td class="num">{o?.status?.succeeded ?? 0} / {o?.spec?.completions ?? 1}</td>
              {/if}
              <td class="muted">{age(r.created, app.now)}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    {/if}
  </section>
{/if}

{#if kind.key !== 'cronjobs.batch' && selector}
  <PodList {ctx} namespace={ns} labelSelector={selector} match={kind.key === 'replicasets.apps' || kind.key === 'jobs.batch' ? (r) => !!r.owners?.some((o) => o.uid === uid) : undefined} />
{/if}

<Conditions conditions={st.conditions ?? []} />

<style>
  .reps {
    display: flex;
    gap: 10px;
    flex-wrap: wrap;
  }
  .rep {
    display: flex;
    flex-direction: column;
    min-width: 96px;
    padding: 10px 14px;
    border-radius: var(--r-lg);
    background: var(--surface);
    border: 1px solid var(--line-soft);
  }
  .rv {
    font-size: 22px;
    font-weight: 620;
    line-height: 1.2;
  }
  .rl {
    color: var(--text-3);
    font-size: var(--fs-sm);
  }
  .wide {
    grid-column: span 2;
  }
  .sm {
    font-size: var(--fs-sm);
  }
  .click {
    cursor: pointer;
  }
  .click:hover td {
    background: var(--hover);
  }
</style>
