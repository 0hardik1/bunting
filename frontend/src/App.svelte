<script lang="ts">
  import { onMount } from 'svelte'
  import { insights } from './lib/insights.svelte'
  import { app } from './lib/state.svelte'
  import Home from './views/Home.svelte'
  import ClusterView from './views/ClusterView.svelte'
  import Palette from './components/Palette.svelte'
  import SettingsModal from './components/SettingsModal.svelte'
  import Customize from './components/Customize.svelte'

  onMount(() => {
    app.init()
    // A click on a notification must work on the start screen too.
    insights.init()
  })

  $effect(() => {
    document.documentElement.dataset.theme = app.theme
  })

  function onKey(e: KeyboardEvent) {
    const meta = e.metaKey || e.ctrlKey
    if (!meta) return
    const k = e.key.toLowerCase()
    if (k === 'k') {
      e.preventDefault()
      app.switcherOpen = false
      app.paletteOpen = !app.paletteOpen
    } else if (k === 'e' && !e.shiftKey) {
      e.preventDefault()
      app.paletteOpen = false
      if (app.route.view === 'home') return
      app.switcherOpen = !app.switcherOpen
    } else if (k === ',') {
      e.preventDefault()
      app.settingsOpen = true
    } else if (k === '[') {
      e.preventDefault()
      app.back()
    } else if (k === ']') {
      e.preventDefault()
      app.forward()
    } else if (k === '0') {
      e.preventDefault()
      app.goHome()
    } else if (/^[1-9]$/.test(k)) {
      const name = app.settings.recent[+k - 1]
      if (name) {
        e.preventDefault()
        app.paletteOpen = false
        app.switcherOpen = false
        app.openContext(name)
      }
    } else if (k === 'r' && !e.shiftKey) {
      // Stop the webview from reloading the page.
      e.preventDefault()
    }
  }

  function onMouse(e: MouseEvent) {
    if (e.button === 3) app.back()
    if (e.button === 4) app.forward()
  }
</script>

<svelte:window onkeydown={onKey} onmouseup={onMouse} />

{#if !app.ready}
  <div class="boot drag"><div class="spinner"></div></div>
{:else if app.route.view === 'home'}
  <Home />
{:else}
  <ClusterView route={app.route} />
{/if}

{#if app.paletteOpen}<Palette />{/if}
{#if app.settingsOpen}<SettingsModal />{/if}
{#if app.customizing}{#key app.customizing}<Customize ctx={app.customizing} />{/key}{/if}

<style>
  .boot {
    height: 100%;
    display: grid;
    place-items: center;
  }
</style>
