<script lang="ts">
  import { SEVERITY_LABELS } from '../../lib/insightsreport'
  import type { Severity } from '../../lib/types'

  // Each severity has its own shape, so that the color is not the only
  // difference. label: false when the text next to the mark already says
  // the severity.
  let { severity, size = 16, label = true }: { severity: Severity; size?: number; label?: boolean } = $props()
</script>

<svg
  class="mark {severity}"
  width={size}
  height={size}
  viewBox="0 0 16 16"
  role={label ? 'img' : undefined}
  aria-label={label ? SEVERITY_LABELS[severity] : undefined}
  aria-hidden={label ? undefined : 'true'}>
  {#if severity === 'critical'}
    <path class="fill" d="M5.1 1h5.8L15 5.1v5.8L10.9 15H5.1L1 10.9V5.1z" />
    <path class="cut" d="M8 4.4v4.2M8 11.4v.1" />
  {:else if severity === 'warning'}
    <path class="fill" d="M8 1.6c.5 0 .9.3 1.2.7l5.6 10c.5 1-.1 2.1-1.2 2.1H2.4c-1.1 0-1.7-1.1-1.2-2.1l5.6-10c.3-.4.7-.7 1.2-.7z" />
    <path class="cut" d="M8 6v3.2M8 11.8v.1" />
  {:else}
    <circle class="ring" cx="8" cy="8" r="6.3" />
    <path class="line" d="M8 7.4v3.4M8 5.1v.1" />
  {/if}
</svg>

<style>
  .mark {
    display: block;
    flex: none;
    fill: none;
    stroke-linecap: round;
  }
  .critical .fill {
    fill: var(--err);
  }
  .warning .fill {
    fill: var(--warn);
  }
  .cut {
    stroke: var(--surface);
    stroke-width: 1.8;
  }
  .ring,
  .line {
    stroke: var(--text-3);
    stroke-width: 1.4;
  }
  .line {
    stroke-width: 1.6;
  }
</style>
