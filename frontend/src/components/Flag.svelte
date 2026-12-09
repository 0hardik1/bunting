<script lang="ts">
  import { hex, type FlagSpec } from '../lib/flags'

  let {
    spec,
    size = 24,
    production = false,
    title = '',
  }: { spec: FlagSpec; size?: number; production?: boolean; title?: string } = $props()

  const uid = Math.random().toString(36).slice(2, 9)
  let a = $derived(hex(spec.colors[0]))
  let b = $derived(hex(spec.colors[1]))
  let c = $derived(hex(spec.colors[2] ?? spec.colors[0]))
  let radius = $derived(size <= 16 ? 3 : size <= 24 ? 4.5 : 5.5)
</script>

<span class="flag" class:prod={production} style="--s:{size}px" title={title || undefined}>
  <svg width={size} height={size} viewBox="0 0 24 24" aria-hidden="true">
    <defs>
      <clipPath id="f{uid}"><rect width="24" height="24" rx={radius} /></clipPath>
    </defs>
    <g clip-path="url(#f{uid})">
      {#if spec.pattern === 0}
        <rect width="24" height="24" fill={b} />
        <rect x="6.5" y="6.5" width="11" height="11" fill={a} />
      {:else if spec.pattern === 1}
        <rect width="12" height="24" fill={a} />
        <rect x="12" width="12" height="24" fill={b} />
      {:else if spec.pattern === 2}
        <rect width="24" height="12" fill={a} />
        <rect y="12" width="24" height="12" fill={b} />
      {:else if spec.pattern === 3}
        <rect width="24" height="24" fill={a} />
        <rect x="9.5" width="5" height="24" fill={b} />
        <rect y="9.5" width="24" height="5" fill={b} />
      {:else if spec.pattern === 4}
        <rect width="24" height="24" fill={a} />
        <path d="M-2 2 2-2 26 22 22 26zM22-2 26 2 2 26-2 22z" fill={b} />
      {:else if spec.pattern === 5}
        <rect width="24" height="24" fill={a} />
        <rect x="12" width="12" height="12" fill={b} />
        <rect y="12" width="12" height="12" fill={b} />
      {:else if spec.pattern === 6}
        <rect width="24" height="24" fill={b} />
        <path d="M0 0H24L0 24z" fill={a} />
      {:else if spec.pattern === 7}
        <rect width="8" height="24" fill={a} />
        <rect x="8" width="8" height="24" fill={b} />
        <rect x="16" width="8" height="24" fill={c} />
      {:else if spec.pattern === 8}
        <rect width="24" height="24" fill={a} />
        <path d="M-6 6 6-6h4.8L-6 10.8zM-6 15.6 15.6-6h4.8L-6 20.4zM-3 27.6 27.6-3v4.8L1.8 27.6zM6.6 27.6 27.6 6.6v4.8L11.4 27.6zM16.2 27.6 27.6 16.2V21L21 27.6z" fill={b} />
      {:else if spec.pattern === 9}
        <rect width="24" height="24" fill={a} />
        <circle cx="12" cy="12" r="6" fill={b} />
      {:else if spec.pattern === 10}
        <rect width="24" height="24" fill={a} />
        {#each [0, 1, 2, 3] as r (r)}
          {#each [0, 1, 2, 3] as col (col)}
            {#if (r + col) % 2 === 1}<rect x={col * 6} y={r * 6} width="6" height="6" fill={b} />{/if}
          {/each}
        {/each}
      {:else}
        <rect width="24" height="24" fill={a} />
        <rect y="7.5" width="24" height="9" fill={b} />
      {/if}
    </g>
    <rect x=".5" y=".5" width="23" height="23" rx={radius - 0.5} fill="none" stroke="var(--flag-edge)" />
  </svg>
  {#if production}<span class="prod-mark" aria-label="Production"></span>{/if}
</span>

<style>
  .flag {
    position: relative;
    display: inline-flex;
    flex: none;
    width: var(--s);
    height: var(--s);
  }
  svg {
    display: block;
  }
  .prod-mark {
    position: absolute;
    right: -3px;
    bottom: -3px;
    width: max(7px, calc(var(--s) * 0.32));
    height: max(7px, calc(var(--s) * 0.32));
    border-radius: 50%;
    background: var(--err);
    box-shadow: 0 0 0 2px var(--flag-ring, var(--bg));
  }
</style>
