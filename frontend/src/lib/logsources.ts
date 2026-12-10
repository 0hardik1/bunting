// The combined log view of a workload: which containers of which pods the
// view follows.

// The kinds that have a Logs tab for all their pods together.
export const LOG_WORKLOADS = ['deployments.apps', 'statefulsets.apps', 'daemonsets.apps', 'replicasets.apps', 'jobs.batch']

export interface LogContainer {
  name: string
  init: boolean
}

// One instance of a container in a pod.
export interface WantedSource {
  // A container that starts again is a new instance and has a new key,
  // because the log of the instance before it ended.
  key: string
  pod: string
  container: string
  running: boolean
}

// The containers that the user can select: those of the pod template, then
// those that only pods have (pods from before a change of the template).
export function workloadContainers(template: any, pods: any[]): LogContainer[] {
  const out: LogContainer[] = []
  const seen = new Set<string>()
  const add = (spec: any) => {
    for (const [list, init] of [
      [spec?.initContainers, true],
      [spec?.containers, false],
    ] as [any[] | undefined, boolean][]) {
      for (const c of list ?? []) {
        if (!c?.name || seen.has(c.name)) continue
        seen.add(c.name)
        out.push({ name: c.name, init })
      }
    }
  }
  add(template)
  for (const p of pods) add(p?.spec)
  return out
}

// The container instances that have a log: the selected container of each
// pod, or with '*' all containers that are not init containers. A container
// that did not start yet has no container ID and no log.
export function wantedSources(pods: any[], container: string): WantedSource[] {
  const out: WantedSource[] = []
  const sorted = pods.filter((p) => p?.metadata?.name).sort((a, b) => (a.metadata.name < b.metadata.name ? -1 : a.metadata.name > b.metadata.name ? 1 : 0))
  for (const p of sorted) {
    const st = p.status ?? {}
    const statuses: any[] = container === '*' ? (st.containerStatuses ?? []) : [...(st.initContainerStatuses ?? []), ...(st.containerStatuses ?? [])].filter((s) => s.name === container)
    for (const s of statuses) {
      if (!s?.containerID) continue
      out.push({ key: `${p.metadata.uid}/${s.name}/${s.containerID}`, pod: p.metadata.name, container: s.name, running: !!s.state?.running })
    }
  }
  return out
}

// The part of a pod name that is different for each pod of the workload:
// the name without the name of the workload at its start. A long result
// keeps its end.
export function shortPodName(pod: string, workload: string, max = 18): string {
  let s = pod.length > workload.length + 1 && pod.startsWith(workload + '-') ? pod.slice(workload.length + 1) : pod
  if (s.length > max) s = '…' + s.slice(s.length - max + 1)
  return s
}
