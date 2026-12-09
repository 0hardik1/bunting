<script lang="ts">
  import Flag from './Flag.svelte'
  import Icon from './Icon.svelte'
  import { autoFlag, COLOR_NAMES, FLAG_COLORS, PATTERNS } from '../lib/flags'
  import { app } from '../lib/state.svelte'
  import type { ContextPrefs } from '../lib/types'

  let { ctx }: { ctx: string } = $props()

  const start: ContextPrefs = { pattern: 0, ...(app.prefs(ctx) ?? {}) }
  const auto = autoFlag(ctx)
  let alias = $state(start.alias ?? '')
  let custom = $state(!!start.custom)
  let pattern = $state(start.custom ? start.pattern : auto.pattern)
  let colors = $state<string[]>(start.custom && start.colors?.length ? [...start.colors] : [...auto.colors])
  let production = $state(!!start.production)
  let tags = $state((start.tags ?? []).join(', '))

  let spec = $derived({ pattern, colors })

  function setColor(slot: number, c: string) {
    const next = [...colors]
    next[slot] = c
    colors = next
    custom = true
  }

  function save() {
    const p: ContextPrefs = {
      alias: alias.trim() || undefined,
      custom,
      pattern: custom ? pattern : 0,
      colors: custom ? colors.slice(0, 3) : undefined,
      production,
      tags: tags
        .split(',')
        .map((t) => t.trim())
        .filter(Boolean),
    }
    app.setPrefs(ctx, p)
    app.customizing = null
  }

  function resetFlag() {
    custom = false
    pattern = auto.pattern
    colors = [...auto.colors]
  }

  function onKey(e: KeyboardEvent) {
    if (e.key === 'Escape') {
      e.stopImmediatePropagation()
      app.customizing = null
    }
    if (e.key === 'Enter' && (e.metaKey || (e.target as HTMLElement).tagName === 'INPUT')) save()
  }
</script>

<svelte:window onkeydown={onKey} />

<div class="scrim" role="presentation" onclick={() => (app.customizing = null)}></div>
<div class="dlg" role="dialog" aria-label="Customize context">
  <header>
    <Flag {spec} size={44} {production} />
    <div class="h">
      <h2>{alias || ctx}</h2>
      <span class="muted">{ctx}</span>
    </div>
    <button class="icon-btn" title="Close" onclick={() => (app.customizing = null)}><Icon name="x" /></button>
  </header>

  <div class="body">
    <label class="row">
      <span class="l">Display name</span>
      <span class="field"><input bind:value={alias} placeholder={ctx} spellcheck="false" /></span>
    </label>

    <div class="row">
      <span class="l">Flag <span class="note">{custom ? 'custom' : 'automatic, from the context name'}</span></span>
      <div class="patterns">
        {#each PATTERNS as p (p.id)}
          <button
            class="pat"
            class:on={pattern === p.id}
            title={p.name}
            onclick={() => {
              pattern = p.id
              custom = true
            }}>
            <Flag spec={{ pattern: p.id, colors }} size={30} />
          </button>
        {/each}
      </div>
      <div class="colors">
        {#each [0, 1, 2] as slot (slot)}
          <div class="slot">
            <span class="sl">{slot === 0 ? 'First color' : slot === 1 ? 'Second color' : 'Third color'}</span>
            <div class="sw">
              {#each COLOR_NAMES as c (c)}
                <button class="swatch" class:on={colors[slot] === c} style="background:{FLAG_COLORS[c]}" title={c} aria-label={c} onclick={() => setColor(slot, c)}></button>
              {/each}
            </div>
          </div>
        {/each}
      </div>
      {#if custom}<button class="linkish reset" onclick={resetFlag}>Use the automatic flag</button>{/if}
    </div>

    <label class="row">
      <span class="l">Tags <span class="note">separate with commas; search finds them</span></span>
      <span class="field"><input bind:value={tags} placeholder="e.g. eu, team-a, sandbox" spellcheck="false" /></span>
    </label>

    <label class="check">
      <input type="checkbox" bind:checked={production} />
      <span>
        <strong>Mark as production</strong>
        <span class="muted">Shows a red mark on the flag and a striped band at the top of the window, so you always know when you look at production.</span>
      </span>
    </label>
  </div>

  <footer>
    <button class="btn" onclick={() => (app.customizing = null)}>Cancel</button>
    <button class="btn primary" onclick={save}>Save</button>
  </footer>
</div>

<style>
  .scrim {
    position: fixed;
    inset: 0;
    background: var(--scrim);
    z-index: 70;
  }
  .dlg {
    position: fixed;
    top: 50%;
    left: 50%;
    transform: translate(-50%, -50%);
    width: min(520px, calc(100vw - 40px));
    max-height: calc(100vh - 60px);
    display: flex;
    flex-direction: column;
    background: var(--surface);
    border-radius: 14px;
    box-shadow: var(--shadow-pop);
    z-index: 71;
    --flag-ring: var(--surface);
  }
  header {
    display: flex;
    align-items: center;
    gap: 14px;
    padding: 18px 18px 14px;
  }
  .h {
    flex: 1;
    min-width: 0;
  }
  h2 {
    margin: 0;
    font-size: var(--fs-xl);
    font-weight: 620;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .body {
    padding: 4px 18px 10px;
    overflow-y: auto;
    display: flex;
    flex-direction: column;
    gap: 18px;
  }
  .row {
    display: flex;
    flex-direction: column;
    gap: 7px;
  }
  .l {
    font-weight: 560;
  }
  .note {
    color: var(--text-3);
    font-weight: 400;
    font-size: var(--fs-sm);
    margin-left: 6px;
  }
  .field {
    height: 32px;
    background: var(--bg);
  }
  .patterns {
    display: grid;
    grid-template-columns: repeat(6, 1fr);
    gap: 6px;
  }
  .pat {
    display: grid;
    place-items: center;
    height: 44px;
    border-radius: 9px;
    border: 1px solid var(--line-soft);
    background: var(--bg);
  }
  .pat:hover {
    border-color: var(--line);
  }
  .pat.on {
    border-color: var(--accent);
    box-shadow: var(--focus-ring);
  }
  .colors {
    display: flex;
    gap: 18px;
    flex-wrap: wrap;
    margin-top: 4px;
  }
  .slot {
    display: flex;
    flex-direction: column;
    gap: 5px;
  }
  .sl {
    color: var(--text-3);
    font-size: var(--fs-sm);
  }
  .sw {
    display: flex;
    gap: 5px;
  }
  .swatch {
    width: 20px;
    height: 20px;
    border-radius: 5px;
    box-shadow: inset 0 0 0 1px var(--flag-edge);
  }
  .swatch.on {
    box-shadow: 0 0 0 2px var(--surface), 0 0 0 4px var(--accent);
  }
  .reset {
    align-self: flex-start;
    font-size: var(--fs-sm);
  }
  .check {
    display: flex;
    gap: 10px;
    align-items: flex-start;
  }
  .check input {
    margin-top: 3px;
  }
  .check span {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .check .muted {
    font-size: var(--fs-sm);
  }
  footer {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
    padding: 14px 18px;
    border-top: 1px solid var(--line-soft);
  }
</style>
