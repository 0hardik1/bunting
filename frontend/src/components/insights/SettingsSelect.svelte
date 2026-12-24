<script lang="ts">
  import Icon from '../Icon.svelte'

  let {
    value,
    options,
    label,
    disabled = false,
    onchange,
  }: { value: string; options: { value: string; label: string }[]; label: string; disabled?: boolean; onchange: (v: string) => void } = $props()
</script>

<span class="sel" class:disabled>
  <select aria-label={label} {value} {disabled} onchange={(e) => onchange(e.currentTarget.value)}>
    {#each options as o (o.value)}<option value={o.value}>{o.label}</option>{/each}
  </select>
  <Icon name="chevron-down" size={12} />
</span>

<style>
  .sel {
    position: relative;
    display: inline-flex;
    align-items: center;
    max-width: 100%;
    height: 28px;
    border-radius: var(--r-md);
    background: var(--bg);
    border: 1px solid var(--line);
  }
  .sel:hover {
    background: var(--surface-2);
  }
  .sel.disabled {
    opacity: 0.5;
  }
  .sel :global(.icon) {
    position: absolute;
    right: 8px;
    color: var(--text-3);
    pointer-events: none;
  }
  select {
    appearance: none;
    -webkit-appearance: none;
    min-width: 0;
    max-width: 100%;
    height: 100%;
    padding: 0 26px 0 10px;
    border: 0;
    background: none;
    text-overflow: ellipsis;
  }
  .sel:focus-within {
    border-color: var(--accent);
    box-shadow: var(--focus-ring);
  }
  select:focus-visible {
    box-shadow: none;
  }
</style>
