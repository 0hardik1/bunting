<script lang="ts">
  // Asks how long to hide a finding, and why. Accepting a risk is for good,
  // so it needs a reason: the next person must know who decided what.
  let {
    mode,
    onsave,
    oncancel,
  }: {
    mode: 'snooze' | 'accept'
    // days 0: accept the finding for good. Resolves when it is saved.
    onsave: (days: number, reason: string) => Promise<void>
    oncancel: () => void
  } = $props()

  let reason = $state('')
  let busy = $state(false)
  let input: HTMLInputElement | undefined = $state()

  $effect(() => {
    input?.focus()
  })

  async function save(days: number) {
    if (busy || (days === 0 && !reason.trim())) return
    busy = true
    await onsave(days, reason.trim())
    busy = false
  }

  function onKey(e: KeyboardEvent) {
    if (e.key === 'Enter' && mode === 'accept') save(0)
  }

  function onFormKey(e: KeyboardEvent) {
    if (e.key !== 'Escape') return
    e.preventDefault()
    e.stopPropagation()
    oncancel()
  }
</script>

<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
<div class="form" role="group" onkeydown={onFormKey} aria-label={mode === 'accept' ? 'Accept the risk' : 'Snooze'}>
  <label class="field">
    <input
      bind:this={input}
      bind:value={reason}
      onkeydown={onKey}
      maxlength="300"
      aria-label="Reason"
      placeholder={mode === 'accept' ? 'Why is this risk OK?' : 'Reason (optional)'}
      autocomplete="off" />
  </label>
  {#if mode === 'accept'}
    <button class="btn" disabled={busy || !reason.trim()} onclick={() => save(0)}>Accept</button>
  {:else}
    {#each [1, 7, 30] as d (d)}
      <button class="btn" disabled={busy} onclick={() => save(d)}>{d === 1 ? '1 day' : `${d} days`}</button>
    {/each}
  {/if}
  <button class="btn ghost" onclick={oncancel}>Cancel</button>
  <p>
    {mode === 'accept'
      ? 'The finding stays hidden. It comes back only if it gets more severe.'
      : 'The finding comes back after this time, or earlier if it gets more severe.'}
  </p>
</div>

<style>
  .form {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 6px;
  }
  .field {
    flex: 1 1 220px;
    max-width: 380px;
    background: var(--bg);
  }
  .btn:disabled {
    opacity: 0.45;
  }
  p {
    flex-basis: 100%;
    margin: 0;
    color: var(--text-3);
    font-size: var(--fs-sm);
  }
</style>
