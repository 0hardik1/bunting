<script lang="ts">
  import { onDestroy, untrack } from 'svelte'

  // A text field that keeps its own copy of the text while the user types.
  // It saves when the user leaves the field, on Enter, and when the dialog
  // closes. It never saves a text that check refuses: check returns what is
  // wrong, or an empty text. With clear, the field is empty again after it
  // saved: it adds to a list.
  let {
    value,
    label,
    placeholder = '',
    multiline = false,
    mono = false,
    width = '',
    clear = false,
    check,
    oncommit,
  }: {
    value: string
    label: string
    placeholder?: string
    multiline?: boolean
    mono?: boolean
    width?: string
    clear?: boolean
    check?: (v: string) => string
    oncommit: (v: string) => void
  } = $props()

  let draft = $state(untrack(() => value))
  let error = $state('')
  // The user typed something that is not saved.
  let dirty = false
  // The last value from outside. commit also runs when the component goes
  // away, and it must not read the value from the parent then.
  let known = untrack(() => value)

  $effect(() => {
    // A new value from outside, for example after a reset.
    known = value
    if (!dirty) draft = known
  })

  function commit() {
    if (!dirty) return
    const v = draft.trim()
    const wrong = check?.(v) ?? ''
    error = wrong
    if (wrong) return
    dirty = false
    draft = clear ? '' : v
    if (v !== known) oncommit(v)
  }

  // The browser sends no blur event for a field that leaves the page.
  onDestroy(commit)

  let area: HTMLTextAreaElement | undefined = $state()
  $effect(() => {
    draft
    if (!area) return
    area.style.height = 'auto'
    area.style.height = `${area.scrollHeight + 2}px`
  })

  function onInput() {
    dirty = true
    error = ''
  }
</script>

<div class="wrap" style:width>
  {#if multiline}
    <textarea bind:this={area} bind:value={draft} rows="1" aria-label={label} aria-invalid={!!error} {placeholder} oninput={onInput} onblur={commit}></textarea>
  {:else}
    <input
      class:mono
      bind:value={draft}
      aria-label={label}
      aria-invalid={!!error}
      {placeholder}
      spellcheck="false"
      autocomplete="off"
      oninput={onInput}
      onblur={commit}
      onkeydown={(e) => e.key === 'Enter' && !e.isComposing && commit()} />
  {/if}
  {#if error}<span class="wrong" role="alert">{error}</span>{/if}
</div>

<style>
  .wrap {
    display: flex;
    flex-direction: column;
    gap: 3px;
    min-width: 0;
  }
  input,
  textarea {
    width: 100%;
    min-width: 0;
    border-radius: var(--r-md);
    border: 1px solid var(--line);
    background: var(--bg);
    outline: none;
    user-select: text;
    -webkit-user-select: text;
  }
  input {
    height: 28px;
    padding: 0 9px;
  }
  input.mono {
    font-family: var(--font-mono);
    font-size: 12px;
  }
  textarea {
    display: block;
    padding: 5px 9px 6px;
    max-height: 180px;
    resize: none;
    line-height: 1.45;
  }
  input::placeholder,
  textarea::placeholder {
    color: var(--text-3);
  }
  input:focus,
  textarea:focus {
    border-color: var(--accent);
    border-radius: var(--r-md);
    box-shadow: var(--focus-ring);
  }
  [aria-invalid='true'] {
    border-color: var(--err);
  }
  .wrong {
    color: var(--err);
    font-size: var(--fs-sm);
  }
</style>
