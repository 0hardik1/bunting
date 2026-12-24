<script lang="ts" module>
  // The names that the claude CLI accepts for the newest model of a family.
  export const MODELS = [
    { value: 'haiku', label: 'Haiku' },
    { value: 'sonnet', label: 'Sonnet' },
    { value: 'opus', label: 'Opus' },
    { value: 'fable', label: 'Fable' },
  ]

  // A short name for a model: "claude-family-1-2" is "Family 1.2".
  export function modelLabel(id: string): string {
    const known = MODELS.find((m) => m.value === id)
    if (known) return known.label
    const m = /^claude-([a-z]+)-(\d+)(?:-(\d{1,2}))?(?:-\d{8})?$/.exec(id)
    if (!m) return id
    return `${m[1][0].toUpperCase()}${m[1].slice(1)} ${m[2]}${m[3] ? `.${m[3]}` : ''}`
  }

  const OTHER = '(other)'
</script>

<script lang="ts">
  import { tick } from 'svelte'
  import SettingsSelect from './SettingsSelect.svelte'
  import SettingsText from './SettingsText.svelte'

  // Select a model by its family, or write a full model name. With
  // fallback, the first choice is an empty value, and fallback is the model
  // that then applies.
  let { value, label, fallback, onchange }: { value: string; label: string; fallback?: string; onchange: (v: string) => void } = $props()

  let writing = $state(false)
  let known = $derived(value === '' || MODELS.some((m) => m.value === value))
  let other = $derived(writing || !known)
  let box: HTMLDivElement | undefined = $state()

  let options = $derived([...(fallback === undefined ? [] : [{ value: '', label: `As the loop (${modelLabel(fallback)})` }]), ...MODELS, { value: OTHER, label: 'Other...' }])

  // The user picked a model from the list. The text field then goes away,
  // and it must not save the name that is still in it.
  let picked = false

  async function pick(v: string) {
    writing = v === OTHER
    picked = !writing
    if (!writing) onchange(v)
    await tick()
    picked = false
    if (!writing) return
    box?.querySelector('input')?.focus()
  }

  function check(v: string): string {
    if (!v) return 'Write the full name of a model.'
    return /^[\w.:@/[\]-]{1,120}$/.test(v) ? '' : 'The name of a model has no spaces.'
  }
</script>

<div class="model" bind:this={box}>
  <SettingsSelect {label} {options} value={other ? OTHER : value} onchange={pick} />
  {#if other}
    <SettingsText
      label="{label}, full name"
      placeholder="claude-..."
      width="190px"
      mono
      value={known ? '' : value}
      {check}
      oncommit={(v) => {
        if (picked) return
        writing = false
        onchange(v)
      }} />
  {/if}
</div>

<style>
  .model {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-start;
    gap: 6px;
  }
</style>
