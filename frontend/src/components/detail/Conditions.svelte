<script lang="ts">
  import { age } from '../../lib/format'
  import { app } from '../../lib/state.svelte'

  let { conditions, title = 'Conditions' }: { conditions: any[]; title?: string } = $props()

  // Some condition types are good when False, for example MemoryPressure.
  const NEGATIVE = /Pressure|Unavailable|Failed|Stalled|Degraded|Disrupted|Error/i

  function tone(c: any): string {
    const neg = NEGATIVE.test(c.type)
    if (c.status === 'Unknown') return 'warn'
    const good = neg ? c.status === 'False' : c.status === 'True'
    return good ? 'ok' : 'err'
  }
</script>

{#if conditions?.length}
  <section class="d-sec">
    <h3>{title}</h3>
    <table class="mtable">
      <thead><tr><th>Type</th><th>Status</th><th>Reason</th><th>Message</th><th>Changed</th></tr></thead>
      <tbody>
        {#each conditions as c (c.type)}
          <tr>
            <td class="ty">{c.type}</td>
            <td><span class="badge {tone(c)}">{c.status}</span></td>
            <td>{c.reason ?? ''}</td>
            <td class="msg selectable">{c.message ?? ''}</td>
            <td class="muted nowrap" title={c.lastTransitionTime}>{c.lastTransitionTime ? `${age(c.lastTransitionTime, app.now)} ago` : ''}</td>
          </tr>
        {/each}
      </tbody>
    </table>
  </section>
{/if}

<style>
  .ty {
    font-weight: 500;
    white-space: nowrap;
  }
  .msg {
    color: var(--text-2);
  }
  .nowrap {
    white-space: nowrap;
  }
</style>
