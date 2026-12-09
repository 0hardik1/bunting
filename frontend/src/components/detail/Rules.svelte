<script lang="ts">
  let { rules, title = 'Rules' }: { rules: any[]; title?: string } = $props()

  const WRITE = new Set(['create', 'update', 'patch', 'delete', 'deletecollection'])
  const DANGER = new Set(['*', 'escalate', 'bind', 'impersonate'])

  function verbTone(v: string, resources: string[]): string {
    if (DANGER.has(v)) return 'err'
    if (WRITE.has(v)) return 'warn'
    if ((v === 'get' || v === 'list' || v === 'watch') && resources.some((r) => r === 'secrets' || r === '*')) return 'warn'
    return 'plain'
  }
</script>

<section class="d-sec">
  <h3>{title} <span class="note">red: can change permissions or do anything; amber: can change objects or read secrets</span></h3>
  {#if rules.length === 0}
    <p class="muted">No rules. This role allows nothing.</p>
  {:else}
    <table class="mtable">
      <thead><tr><th>API groups</th><th>Resources</th><th>Names</th><th>Verbs</th></tr></thead>
      <tbody>
        {#each rules as r, i (i)}
          <tr>
            <td class="mono sm">
              {#if r.nonResourceURLs}<span class="muted">URLs</span>{:else}{(r.apiGroups ?? []).map((g: string) => (g === '' ? 'core' : g)).join(', ')}{/if}
            </td>
            <td class="mono sm">{(r.resources ?? r.nonResourceURLs ?? []).join(', ')}</td>
            <td class="mono sm muted">{(r.resourceNames ?? []).join(', ') || 'all'}</td>
            <td>
              <span class="verbs">
                {#each r.verbs ?? [] as v (v)}<span class="badge {verbTone(v, r.resources ?? [])}">{v}</span>{/each}
              </span>
            </td>
          </tr>
        {/each}
      </tbody>
    </table>
  {/if}
</section>

<style>
  .sm {
    font-size: 11.5px;
  }
  .verbs {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
  }
</style>
