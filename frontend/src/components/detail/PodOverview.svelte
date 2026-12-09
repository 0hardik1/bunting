<script lang="ts">
  import Icon from '../Icon.svelte'
  import Conditions from './Conditions.svelte'
  import { age, localTime } from '../../lib/format'
  import { app } from '../../lib/state.svelte'

  let { ctx, obj }: { ctx: string; obj: any } = $props()

  let spec = $derived(obj.spec ?? {})
  let st = $derived(obj.status ?? {})
  let ns = $derived(obj.metadata?.namespace ?? '')

  let statuses = $derived.by(() => {
    const m = new Map<string, any>()
    for (const s of [...(st.initContainerStatuses ?? []), ...(st.containerStatuses ?? []), ...(st.ephemeralContainerStatuses ?? [])]) m.set(s.name, s)
    return m
  })

  let containers = $derived([
    ...(spec.initContainers ?? []).map((c: any) => ({ c, role: c.restartPolicy === 'Always' ? 'Sidecar' : 'Init container' })),
    ...(spec.containers ?? []).map((c: any) => ({ c, role: '' })),
    ...(spec.ephemeralContainers ?? []).map((c: any) => ({ c, role: 'Ephemeral' })),
  ])

  function stateOf(s: any): { text: string; tone: string; detail: string } {
    if (!s) return { text: 'Not started', tone: 'plain', detail: '' }
    if (s.state?.running) return { text: 'Running', tone: 'ok', detail: `Started ${age(s.state.running.startedAt, app.now)} ago` }
    if (s.state?.waiting) {
      const r = s.state.waiting.reason ?? 'Waiting'
      return { text: r, tone: /BackOff|Err|Invalid|Crash/.test(r) ? 'err' : 'warn', detail: s.state.waiting.message ?? '' }
    }
    if (s.state?.terminated) {
      const t = s.state.terminated
      return {
        text: t.reason ?? 'Terminated',
        tone: t.exitCode === 0 ? 'ok' : 'err',
        detail: `Exit code ${t.exitCode}${t.signal ? `, signal ${t.signal}` : ''}, finished ${age(t.finishedAt, app.now)} ago`,
      }
    }
    return { text: 'Unknown', tone: 'warn', detail: '' }
  }

  // A short explanation of common exit codes.
  function exitHint(code: number, reason: string): string {
    if (reason === 'OOMKilled') return 'The container used more memory than its limit, and the kernel stopped it.'
    if (code === 137) return 'Code 137 is SIGKILL: often out of memory or a failed liveness probe.'
    if (code === 143) return 'Code 143 is SIGTERM: the container was asked to stop.'
    if (code === 1) return 'Code 1 is a general application error. Look at the previous logs.'
    if (code === 126 || code === 127) return 'The command was not found or could not run. Check the image and the command.'
    if (code === 255) return 'Code 255 often means the runtime stopped the container, for example after a restart of the node or Docker.'
    return ''
  }

  function probe(p: any): string {
    if (!p) return ''
    let what = ''
    if (p.httpGet) what = `HTTP GET ${p.httpGet.scheme === 'HTTPS' ? 'https' : 'http'}://:${p.httpGet.port}${p.httpGet.path ?? '/'}`
    else if (p.tcpSocket) what = `TCP :${p.tcpSocket.port}`
    else if (p.exec) what = `exec ${(p.exec.command ?? []).join(' ')}`
    else if (p.grpc) what = `gRPC :${p.grpc.port}`
    const parts = [what]
    if (p.initialDelaySeconds) parts.push(`after ${p.initialDelaySeconds}s`)
    parts.push(`every ${p.periodSeconds ?? 10}s`)
    if (p.failureThreshold && p.failureThreshold !== 3) parts.push(`${p.failureThreshold} failures`)
    return parts.join(', ')
  }

  function volumeSource(v: any): { type: string; kind?: string; name?: string; text: string } {
    if (v.configMap) return { type: 'ConfigMap', kind: 'ConfigMap', name: v.configMap.name, text: v.configMap.name }
    if (v.secret) return { type: 'Secret', kind: 'Secret', name: v.secret.secretName, text: v.secret.secretName }
    if (v.persistentVolumeClaim) return { type: 'PVC', kind: 'PersistentVolumeClaim', name: v.persistentVolumeClaim.claimName, text: v.persistentVolumeClaim.claimName }
    if (v.emptyDir) return { type: 'emptyDir', text: v.emptyDir.medium === 'Memory' ? 'in memory' : v.emptyDir.sizeLimit ?? '' }
    if (v.hostPath) return { type: 'hostPath', text: v.hostPath.path }
    if (v.projected) {
      const src = (v.projected.sources ?? []).map((s: any) => Object.keys(s)[0]).join(', ')
      return { type: 'projected', text: src }
    }
    if (v.downwardAPI) return { type: 'downwardAPI', text: '' }
    if (v.csi) return { type: 'CSI', text: v.csi.driver }
    if (v.nfs) return { type: 'NFS', text: `${v.nfs.server}:${v.nfs.path}` }
    const k = Object.keys(v).find((x) => x !== 'name') ?? ''
    return { type: k, text: '' }
  }

  function envRefs(c: any): { kind: string; name: string; text: string }[] {
    const out: { kind: string; name: string; text: string }[] = []
    for (const f of c.envFrom ?? []) {
      if (f.configMapRef) out.push({ kind: 'ConfigMap', name: f.configMapRef.name, text: 'all keys' })
      if (f.secretRef) out.push({ kind: 'Secret', name: f.secretRef.name, text: 'all keys' })
    }
    for (const e of c.env ?? []) {
      if (e.valueFrom?.configMapKeyRef) out.push({ kind: 'ConfigMap', name: e.valueFrom.configMapKeyRef.name, text: `${e.name} from ${e.valueFrom.configMapKeyRef.key}` })
      if (e.valueFrom?.secretKeyRef) out.push({ kind: 'Secret', name: e.valueFrom.secretKeyRef.name, text: `${e.name} from ${e.valueFrom.secretKeyRef.key}` })
    }
    return out
  }

  function securityFlags(c: any): { text: string; risk: boolean }[] {
    const sc = c.securityContext ?? {}
    const psc = spec.securityContext ?? {}
    const out: { text: string; risk: boolean }[] = []
    if (sc.privileged) out.push({ text: 'privileged', risk: true })
    if (sc.allowPrivilegeEscalation === true) out.push({ text: 'allowPrivilegeEscalation', risk: true })
    const user = sc.runAsUser ?? psc.runAsUser
    if (user === 0) out.push({ text: 'runs as root (UID 0)', risk: true })
    else if (user !== undefined) out.push({ text: `UID ${user}`, risk: false })
    if (sc.runAsNonRoot ?? psc.runAsNonRoot) out.push({ text: 'runAsNonRoot', risk: false })
    if (sc.readOnlyRootFilesystem) out.push({ text: 'read-only root filesystem', risk: false })
    for (const cap of sc.capabilities?.add ?? []) out.push({ text: `+${cap}`, risk: true })
    if ((sc.capabilities?.drop ?? []).includes('ALL')) out.push({ text: 'drops ALL capabilities', risk: false })
    return out
  }

  let podRisks = $derived([spec.hostNetwork && 'hostNetwork', spec.hostPID && 'hostPID', spec.hostIPC && 'hostIPC'].filter(Boolean) as string[])

  function openLogs(name: string, previous = false) {
    app.navigate(
      { view: 'cluster', ctx, page: 'detail', key: 'pods', ns, name: obj.metadata.name, tab: 'logs', container: name, previous: previous || undefined },
      { replace: true },
    )
  }
</script>

<section class="d-sec facts">
  <div class="fact"><span class="l">Phase</span><span class="v tone-{st.phase === 'Running' || st.phase === 'Succeeded' ? 'ok' : st.phase === 'Failed' ? 'err' : 'warn'}">{st.phase ?? 'Unknown'}</span></div>
  <div class="fact">
    <span class="l">Node</span>
    <span class="v">{#if spec.nodeName}<button class="linkish" onclick={() => app.openObject(ctx, 'nodes', '', spec.nodeName)}>{spec.nodeName}</button>{:else}<span class="muted">Not scheduled</span>{/if}</span>
  </div>
  <div class="fact"><span class="l">Pod IP</span><span class="v mono selectable">{st.podIP ?? '–'}</span></div>
  <div class="fact"><span class="l">Host IP</span><span class="v mono selectable">{st.hostIP ?? '–'}</span></div>
  <div class="fact">
    <span class="l">Service account</span>
    <span class="v"><button class="linkish" onclick={() => app.openObject(ctx, 'serviceaccounts', ns, spec.serviceAccountName ?? 'default')}>{spec.serviceAccountName ?? 'default'}</button>
      {#if spec.automountServiceAccountToken === false}<span class="muted"> (token not mounted)</span>{/if}</span>
  </div>
  <div class="fact"><span class="l">QoS class</span><span class="v" title="Guaranteed: requests equal limits. Burstable: some requests. BestEffort: no requests or limits, evicted first.">{st.qosClass ?? '–'}</span></div>
  <div class="fact"><span class="l">Started</span><span class="v">{st.startTime ? `${age(st.startTime, app.now)} ago` : '–'}</span></div>
  <div class="fact"><span class="l">Restart policy</span><span class="v">{spec.restartPolicy ?? 'Always'}</span></div>
  {#if spec.priorityClassName}<div class="fact"><span class="l">Priority class</span><span class="v">{spec.priorityClassName}</span></div>{/if}
  {#if podRisks.length}
    <div class="fact"><span class="l">Host access</span><span class="v labels">{#each podRisks as r (r)}<span class="badge err">{r}</span>{/each}</span></div>
  {/if}
  {#if st.reason || st.message}
    <div class="fact span"><span class="l">Reason</span><span class="v selectable"><strong>{st.reason ?? ''}</strong> {st.message ?? ''}</span></div>
  {/if}
</section>

<section class="d-sec">
  <h3>Containers <span class="note">{containers.length}</span></h3>
  <div class="ctrs">
    {#each containers as { c, role } (c.name)}
      {@const s = statuses.get(c.name)}
      {@const state = stateOf(s)}
      {@const last = s?.lastState?.terminated}
      {@const refs = envRefs(c)}
      {@const sec = securityFlags(c)}
      <article class="ctr panel-box">
        <header class="c-head">
          <Icon name="box" size={16} />
          <div class="c-title">
            <span class="c-name">{c.name}{#if role}<span class="role">{role}</span>{/if}</span>
            <span class="c-img mono selectable" title={s?.imageID ?? ''}>{c.image}</span>
          </div>
          <div class="c-actions">
            <button class="btn ghost" onclick={() => openLogs(c.name)}><Icon name="logs" size={14} />Logs</button>
          </div>
        </header>
        <div class="c-body">
          <div class="c-state">
            <span class="badge {state.tone}">{state.text}</span>
            {#if s?.ready}<span class="badge ok"><Icon name="check" size={12} />Ready</span>{:else if s}<span class="badge plain">Not ready</span>{/if}
            {#if s?.started}<span class="badge plain">Started</span>{/if}
            <span class="restarts" class:hot={(s?.restartCount ?? 0) > 0}>{s?.restartCount ?? 0} restarts</span>
          </div>
          {#if state.detail}<p class="c-detail selectable">{state.detail}</p>{/if}

          {#if last}
            <div class="last">
              <span class="l">Last termination</span>
              <div>
                <strong class="tone-err">{last.reason ?? 'Terminated'}</strong>, exit code {last.exitCode}, {age(last.finishedAt, app.now)} ago
                {#if exitHint(last.exitCode, last.reason)}<p class="hint">{exitHint(last.exitCode, last.reason)}</p>{/if}
                <button class="linkish prev" onclick={() => openLogs(c.name, true)}>Show the logs of the previous container</button>
                {#if last.message}<pre class="code-block">{last.message}</pre>{/if}
              </div>
            </div>
          {/if}

          <div class="facts c-facts">
            <div class="fact">
              <span class="l">Requests</span>
              <span class="v">{#if c.resources?.requests}CPU {c.resources.requests.cpu ?? '–'}, memory {c.resources.requests.memory ?? '–'}{:else}<span class="muted">None</span>{/if}</span>
            </div>
            <div class="fact">
              <span class="l">Limits</span>
              <span class="v">{#if c.resources?.limits}CPU {c.resources.limits.cpu ?? '–'}, memory {c.resources.limits.memory ?? '–'}{:else}<span class="muted">None</span>{/if}</span>
            </div>
            {#if c.ports?.length}
              <div class="fact">
                <span class="l">Ports</span>
                <span class="v labels">{#each c.ports as p, i (i)}<span class="lchip">{p.name ? `${p.name} ` : ''}{p.containerPort}/{p.protocol ?? 'TCP'}</span>{/each}</span>
              </div>
            {/if}
            {#if c.command || c.args}
              <div class="fact span">
                <span class="l">Command</span>
                <span class="v mono selectable cmd">{[...(c.command ?? []), ...(c.args ?? [])].join(' ')}</span>
              </div>
            {/if}
            {#if c.livenessProbe || c.readinessProbe || c.startupProbe}
              <div class="fact span">
                <span class="l">Probes</span>
                <span class="v probes">
                  {#if c.startupProbe}<span><span class="muted">Startup</span> {probe(c.startupProbe)}</span>{/if}
                  {#if c.livenessProbe}<span><span class="muted">Liveness</span> {probe(c.livenessProbe)}</span>{/if}
                  {#if c.readinessProbe}<span><span class="muted">Readiness</span> {probe(c.readinessProbe)}</span>{/if}
                </span>
              </div>
            {/if}
            {#if c.env?.length || refs.length}
              <div class="fact span">
                <span class="l">Environment</span>
                <span class="v">
                  {c.env?.length ?? 0} {c.env?.length === 1 ? 'variable' : 'variables'}
                  {#each refs as r, i (i)}
                    <br /><span class="muted">{r.text} in</span>
                    <button class="linkish" onclick={() => app.openObject(ctx, r.kind === 'Secret' ? 'secrets' : 'configmaps', ns, r.name)}>{r.kind} {r.name}</button>
                  {/each}
                </span>
              </div>
            {/if}
            {#if c.volumeMounts?.length}
              <div class="fact span">
                <span class="l">Mounts</span>
                <span class="v mounts">
                  {#each c.volumeMounts as m (m.mountPath)}
                    <span><span class="mono">{m.mountPath}</span> <span class="muted">from {m.name}{m.readOnly ? ', read-only' : ''}</span></span>
                  {/each}
                </span>
              </div>
            {/if}
            {#if sec.length}
              <div class="fact span">
                <span class="l">Security</span>
                <span class="v labels">{#each sec as f (f.text)}<span class="badge {f.risk ? 'warn' : 'plain'}">{f.text}</span>{/each}</span>
              </div>
            {/if}
          </div>
        </div>
      </article>
    {/each}
  </div>
</section>

{#if spec.volumes?.length}
  <section class="d-sec">
    <h3>Volumes <span class="note">{spec.volumes.length}</span></h3>
    <table class="mtable">
      <thead><tr><th>Name</th><th>Type</th><th>Source</th></tr></thead>
      <tbody>
        {#each spec.volumes as v (v.name)}
          {@const src = volumeSource(v)}
          <tr>
            <td>{v.name}</td>
            <td class="muted">{src.type}</td>
            <td>
              {#if src.kind && src.name}
                <button
                  class="linkish"
                  onclick={() => app.openObject(ctx, src.kind === 'Secret' ? 'secrets' : src.kind === 'ConfigMap' ? 'configmaps' : 'persistentvolumeclaims', ns, src.name!)}>{src.text}</button>
              {:else}<span class="mono">{src.text}</span>{/if}
            </td>
          </tr>
        {/each}
      </tbody>
    </table>
  </section>
{/if}

{#if spec.nodeSelector || spec.tolerations?.length || spec.affinity}
  <section class="d-sec">
    <h3>Scheduling</h3>
    <div class="facts">
      {#if spec.nodeSelector}
        <div class="fact span"><span class="l">Node selector</span><span class="v labels">{#each Object.entries(spec.nodeSelector) as [k, v] (k)}<span class="lchip"><span class="k">{k}</span>{v}</span>{/each}</span></div>
      {/if}
      {#if spec.tolerations?.length}
        <div class="fact span">
          <span class="l">Tolerations</span>
          <span class="v tols">
            {#each spec.tolerations as t, i (i)}
              <span>{t.key ?? 'all taints'}{t.operator === 'Equal' ? `=${t.value ?? ''}` : ''}: {t.operator ?? 'Equal'}{t.effect ? ` (${t.effect})` : ''}{t.tolerationSeconds ? ` for ${t.tolerationSeconds}s` : ''}</span>
            {/each}
          </span>
        </div>
      {/if}
      {#if spec.affinity}
        <div class="fact span"><span class="l">Affinity</span><span class="v muted">{Object.keys(spec.affinity).join(', ')}. See the YAML tab for the rules.</span></div>
      {/if}
    </div>
  </section>
{/if}

<Conditions conditions={st.conditions ?? []} />

<style>
  .facts .span {
    grid-column: 1 / -1;
  }
  .ctrs {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(min(560px, 100%), 1fr));
    gap: 12px;
  }
  .ctr {
    overflow: hidden;
  }
  .c-head {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 12px 14px;
    border-bottom: 1px solid var(--line-soft);
    color: var(--text-2);
  }
  .c-title {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .c-name {
    display: flex;
    align-items: center;
    gap: 8px;
    color: var(--text);
    font-weight: 600;
    font-size: var(--fs-lg);
  }
  .role {
    color: var(--text-3);
    font-weight: 400;
    font-size: var(--fs-sm);
  }
  .c-img {
    color: var(--text-2);
    font-size: 11.5px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .c-body {
    padding: 12px 14px 14px;
  }
  .c-state {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
  }
  .restarts {
    margin-left: auto;
    color: var(--text-2);
    font-size: var(--fs-sm);
  }
  .restarts.hot {
    color: var(--warn);
    font-weight: 500;
  }
  .c-detail {
    margin: 8px 0 0;
    color: var(--text-2);
    font-size: var(--fs-sm);
  }
  .last {
    display: grid;
    grid-template-columns: 120px 1fr;
    gap: 10px;
    margin-top: 12px;
    padding: 10px 12px;
    border-radius: var(--r-md);
    background: var(--err-bg);
  }
  .last .l {
    color: var(--text-2);
    font-size: var(--fs-sm);
  }
  .hint {
    margin: 4px 0 0;
    color: var(--text-2);
    font-size: var(--fs-sm);
  }
  .prev {
    margin-top: 6px;
    font-size: var(--fs-sm);
  }
  .last .code-block {
    margin-top: 8px;
    max-height: 160px;
  }
  .c-facts {
    margin-top: 14px;
    grid-template-columns: repeat(auto-fill, minmax(200px, 1fr));
  }
  .cmd {
    font-size: 11.5px;
  }
  .probes,
  .mounts,
  .tols {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .mounts .mono {
    font-size: 11.5px;
  }
</style>
