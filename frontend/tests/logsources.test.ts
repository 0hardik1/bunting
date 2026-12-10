import assert from 'node:assert/strict'
import { test } from 'node:test'
import { shortPodName, wantedSources, workloadContainers } from '../src/lib/logsources.ts'

function pod(name: string, statuses: any[], init: any[] = []) {
  return {
    metadata: { name, uid: 'uid-' + name },
    spec: { initContainers: init.map((s) => ({ name: s.name })), containers: statuses.map((s) => ({ name: s.name })) },
    status: { containerStatuses: statuses, initContainerStatuses: init },
  }
}
const run = (name: string, id: string) => ({ name, containerID: id, state: { running: {} } })

test('all containers: each started container of each pod, without init containers', () => {
  const pods = [
    pod('web-b', [run('app', 'c3'), run('proxy', 'c4')], [{ name: 'setup', containerID: 'c0', state: { terminated: {} } }]),
    pod('web-a', [run('app', 'c1'), { name: 'proxy', state: { waiting: { reason: 'ContainerCreating' } } }]),
  ]
  assert.deepEqual(
    wantedSources(pods, '*').map((s) => `${s.pod}/${s.container}`),
    ['web-a/app', 'web-b/app', 'web-b/proxy'],
  )
  assert.deepEqual(
    wantedSources(pods, 'app').map((s) => s.key),
    ['uid-web-a/app/c1', 'uid-web-b/app/c3'],
  )
  // An init container is selected by its name only.
  assert.deepEqual(
    wantedSources(pods, 'setup').map((s) => [s.pod, s.running]),
    [['web-b', false]],
  )
  assert.deepEqual(wantedSources(pods, 'no-such-container'), [])
  assert.deepEqual(wantedSources([{}, { metadata: { name: 'x' } }], '*'), [])
})

test('a container that starts again has a new key', () => {
  const before = wantedSources([pod('web-a', [run('app', 'c1')])], '*')
  // CrashLoopBackOff: the container waits, and its ID is that of the instance that ended.
  const crashed = wantedSources([pod('web-a', [{ name: 'app', containerID: 'c1', state: { waiting: { reason: 'CrashLoopBackOff' } } }])], '*')
  const after = wantedSources([pod('web-a', [run('app', 'c2')])], '*')
  assert.equal(crashed[0].key, before[0].key)
  assert.equal(crashed[0].running, false)
  assert.notEqual(after[0].key, before[0].key)
})

test('the containers of a workload', () => {
  const template = { initContainers: [{ name: 'setup' }], containers: [{ name: 'app' }, { name: 'proxy' }] }
  const old = { spec: { containers: [{ name: 'app' }, { name: 'legacy' }] } }
  assert.deepEqual(workloadContainers(template, [old, {}]), [
    { name: 'setup', init: true },
    { name: 'app', init: false },
    { name: 'proxy', init: false },
    { name: 'legacy', init: false },
  ])
  assert.deepEqual(workloadContainers(undefined, []), [])
})

test('the short name of a pod', () => {
  assert.equal(shortPodName('web-5d46f79767-fhbqx', 'web'), '5d46f79767-fhbqx')
  assert.equal(shortPodName('web-0', 'web'), '0')
  assert.equal(shortPodName('other-pod', 'web'), 'other-pod')
  assert.equal(shortPodName('web-', 'web'), 'web-')
  // The end of a long name is the part that is different for each pod.
  assert.equal(shortPodName('a-very-long-deployment-name-that-was-cut-5d46f79767-fhbqx', 'web'), '…-5d46f79767-fhbqx')
  assert.equal(shortPodName('a-very-long-deployment-name-that-was-cut-5d46f79767-fhbqx', 'web').length, 18)
})
