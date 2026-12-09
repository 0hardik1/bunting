<script lang="ts">
  import { tick } from 'svelte'
  import Flag from '../components/Flag.svelte'
  import Icon from '../components/Icon.svelte'
  import { app, type Probe } from '../lib/state.svelte'
  import type { ContextInfo } from '../lib/types'

  let q = $state('')
  let sel = $state(0)
  let input: HTMLInputElement | undefined = $state()
  let listEl: HTMLDivElement | undefined = $state()

  $effect(() => {
    input?.focus()
  })

  function host(server: string): string {
    try {
      const u = new URL(server)
      return u.port ? `${u.hostname}:${u.port}` : u.hostname
    } catch {
      return server
    }
  }

  function haystack(c: ContextInfo): string {
    const p = app.prefs(c.name)
    return [c.name, p?.alias, c.cluster, c.user, c.server, c.provider, c.namespace, ...(p?.tags ?? [])]
      .filter(Boolean)
      .join(' ')
      .toLowerCase()
  }

  let filtered = $derived.by(() => {
    const terms = q.toLowerCase().split(/\s+/).filter(Boolean)
    const list = app.contexts.filter((c) => terms.every((t) => haystack(c).includes(t)))
    if (!terms.length) return list
    const t0 = terms[0]
    return [...list].sort((a, b) => {
      const as = (app.displayName(a.name).toLowerCase().startsWith(t0) ? 0 : 1) - (app.displayName(b.name).toLowerCase().startsWith(t0) ? 0 : 1)
      return as || a.name.localeCompare(b.name)
    })
  })

  let recent = $derived(app.settings.recent.filter((n) => app.contexts.some((c) => c.name === n)).slice(0, 6))

  $effect(() => {
    if (sel >= filtered.length) sel = Math.max(0, filtered.length - 1)
  })

  $effect(() => {
    q
    sel = 0
  })

  async function move(d: number) {
    if (!filtered.length) return
    sel = (sel + d + filtered.length) % filtered.length
    await tick()
    listEl?.querySelector('.row.sel')?.scrollIntoView({ block: 'nearest' })
  }

  function onKey(e: KeyboardEvent) {
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      move(1)
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      move(-1)
    } else if (e.key === 'Enter') {
      e.preventDefault()
      const c = filtered[sel]
      if (c) app.openContext(c.name)
    } else if (e.key === 'Escape') {
      q = ''
    }
  }

  function statusOf(p: Probe | undefined): { tone: string; text: string; title: string } {
    if (!p || p === 'checking') return { tone: 'pulse', text: 'Checking', title: '' }
    if (p.reachable) return { tone: 'ok', text: p.version || 'Reachable', title: p.version ? `API server ${p.version}, answered in ${p.latencyMs} ms` : 'The API server answered' }
    const stopped = /refused/i.test(p.error)
    return { tone: 'hollow', text: stopped ? 'Not running' : 'Unreachable', title: p.error }
  }

  function shortcut(name: string): string {
    const i = app.settings.recent.indexOf(name)
    return i >= 0 && i < 9 ? `⌘${i + 1}` : ''
  }

  let fileLabel = $derived(
    app.files.length === 0
      ? 'No kubeconfig file found'
      : app.files.map((f) => f.replace(/^\/Users\/[^/]+/, '~')).join(', '),
  )
</script>

<div class="home">
  <div class="titlebar drag"></div>
  <div class="scroll">
    <div class="col">
      <header class="brand">
        <Flag spec={{ pattern: 1, colors: ['yellow', 'blue'] }} size={34} title="Signal flag K: I wish to communicate with you" />
        <div>
          <h1>Bunting</h1>
          <p>Choose a context to explore. Bunting only reads from your clusters and never changes them.</p>
        </div>
      </header>

      <div class="searchrow">
        <label class="search field">
          <Icon name="search" size={17} />
          <input
            bind:this={input}
            bind:value={q}
            onkeydown={onKey}
            placeholder="Search {app.contexts.length} contexts by name, cluster, server or tag"
            spellcheck="false"
            autocomplete="off" />
          <span class="kbd">↑↓</span><span class="kbd">↵</span>
        </label>
        <button class="icon-btn big" title="Read the kubeconfig files again" onclick={() => app.loadContexts()}>
          <Icon name="refresh" size={17} />
        </button>
        <button class="icon-btn big" title="Settings (⌘,)" onclick={() => (app.settingsOpen = true)}>
          <Icon name="gear" size={17} />
        </button>
      </div>

      {#if recent.length && !q}
        <section class="recent">
          <h2>Recent</h2>
          <div class="chips">
            {#each recent as name (name)}
              {@const st = statusOf(app.probes[name])}
              <button class="rchip" onclick={() => app.openContext(name)} title={st.title || name}>
                <Flag spec={app.flag(name)} size={20} production={app.isProduction(name)} />
                <span class="rname">{app.displayName(name)}</span>
                <span class="dot {st.tone}"></span>
                <span class="kbd">⌘{app.settings.recent.indexOf(name) + 1}</span>
              </button>
            {/each}
          </div>
        </section>
      {/if}

      <section class="all">
        <div class="list-head">
          <h2>{q ? `${filtered.length} of ${app.contexts.length} contexts` : 'All contexts'}</h2>
          <span class="src" title={app.files.join('\n')}>{fileLabel}</span>
        </div>

        {#if app.contextsError}
          <div class="notice err"><Icon name="alert" /> {app.contextsError}</div>
        {/if}

        <div class="list" bind:this={listEl} role="listbox" aria-label="Contexts">
          {#each filtered as c, i (c.name)}
            {@const st = statusOf(app.probes[c.name])}
            {@const p = app.prefs(c.name)}
            <div
              class="row"
              class:sel={i === sel}
              class:down={st.tone === 'hollow'}
              role="option"
              tabindex="-1"
              aria-selected={i === sel}
              onclick={() => app.openContext(c.name)}
              onkeydown={() => {}}
              onmousemove={() => (sel = i)}>
              <Flag spec={app.flag(c.name)} size={30} production={app.isProduction(c.name)} />
              <div class="main">
                <div class="name">
                  <span class="n">{app.displayName(c.name)}</span>
                  {#if p?.alias}<span class="real">{c.name}</span>{/if}
                  {#if c.current}<span class="chip" title="The current-context in your kubeconfig">kubectl current</span>{/if}
                  {#if app.isProduction(c.name)}<span class="chip prod">Production</span>{/if}
                </div>
                <div class="sub">
                  <span title={c.server}>{host(c.server)}</span>
                  <span title="User">{c.user}</span>
                  {#if c.namespace}<span title="Default namespace">ns {c.namespace}</span>{/if}
                </div>
              </div>
              <div class="tags">
                {#each p?.tags ?? [] as t (t)}<span class="chip">{t}</span>{/each}
                {#if c.provider}<span class="chip provider" title={c.auth}>{c.provider}</span>{/if}
              </div>
              <div class="status" title={st.title}>
                <span class="dot {st.tone}"></span>
                <span class="st-text">{st.text}</span>
                {#if app.probes[c.name] && app.probes[c.name] !== 'checking' && (app.probes[c.name] as any).reachable}
                  <span class="lat num">{(app.probes[c.name] as any).latencyMs} ms</span>
                {/if}
              </div>
              <span class="sc">{#if shortcut(c.name)}<span class="kbd">{shortcut(c.name)}</span>{/if}</span>
              <button
                class="icon-btn custom"
                title="Customize flag, name and tags"
                onclick={(e) => {
                  e.stopPropagation()
                  app.customizing = c.name
                }}>
                <Icon name="palette" />
              </button>
            </div>
          {:else}
            {#if !app.loadingContexts}
              <div class="empty">
                {#if q}
                  <strong>No context matches “{q}”.</strong>
                  <span>Search looks at names, clusters, servers, users, providers and tags.</span>
                {:else}
                  <strong>No contexts found.</strong>
                  <span>Create a local cluster, for example with <span class="mono">kind create cluster</span>, or add a kubeconfig file in Settings.</span>
                {/if}
              </div>
            {/if}
          {/each}
        </div>
      </section>

      <footer class="foot">
        <span><span class="kbd">⌘K</span> search a cluster</span>
        <span><span class="kbd">⌘1</span>…<span class="kbd">⌘9</span> open a recent context</span>
        <span><span class="kbd">⌘,</span> settings</span>
      </footer>
    </div>
  </div>
</div>

<style>
  .home {
    height: 100%;
    display: flex;
    flex-direction: column;
  }
  .titlebar {
    height: var(--titlebar);
    flex: none;
  }
  .scroll {
    flex: 1;
    overflow: auto;
  }
  .col {
    max-width: 920px;
    margin: 0 auto;
    padding: 4vh 32px 40px;
  }
  .brand {
    display: flex;
    align-items: center;
    gap: 16px;
    margin-bottom: 26px;
  }
  h1 {
    margin: 0;
    font-size: var(--fs-2xl);
    font-weight: 650;
    letter-spacing: -0.02em;
    line-height: 1.1;
  }
  .brand p {
    margin: 4px 0 0;
    color: var(--text-2);
  }
  .searchrow {
    display: flex;
    gap: 8px;
    align-items: center;
  }
  .search {
    flex: 1;
    height: 44px;
    padding: 0 14px;
    border-radius: 10px;
    font-size: var(--fs-lg);
    background: var(--surface);
  }
  .search .kbd {
    flex: none;
  }
  .icon-btn.big {
    width: 44px;
    height: 44px;
    border-radius: 10px;
    border: 1px solid var(--line);
    background: var(--surface);
  }
  h2 {
    margin: 0;
    font-size: var(--fs-sm);
    font-weight: 500;
    color: var(--text-3);
  }
  .recent {
    margin-top: 26px;
  }
  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    margin-top: 9px;
  }
  .rchip {
    display: inline-flex;
    align-items: center;
    gap: 9px;
    height: 38px;
    padding: 0 10px 0 9px;
    border-radius: 9px;
    background: var(--surface);
    border: 1px solid var(--line-soft);
    font-weight: 500;
  }
  .rchip:hover {
    background: var(--surface-2);
  }
  .rname {
    max-width: 220px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .all {
    margin-top: 26px;
  }
  .list-head {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 16px;
    margin-bottom: 9px;
  }
  .src {
    color: var(--text-3);
    font-size: var(--fs-sm);
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .list {
    border: 1px solid var(--line-soft);
    border-radius: var(--r-lg);
    background: var(--bg-side);
    overflow: hidden;
  }
  .row {
    display: grid;
    grid-template-columns: 30px minmax(0, 1fr) auto 150px 34px 28px;
    align-items: center;
    gap: 14px;
    padding: 11px 12px 11px 14px;
    border-bottom: 1px solid var(--line-soft);
  }
  .row:last-child {
    border-bottom: 0;
  }
  .row.sel {
    background: var(--hover-2);
  }
  .row.down .n {
    color: var(--text-2);
  }
  .main {
    min-width: 0;
  }
  .name {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
  }
  .n {
    font-size: var(--fs-lg);
    font-weight: 560;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .real {
    color: var(--text-3);
    font-size: var(--fs-sm);
  }
  .chip.prod {
    background: var(--err-bg);
    color: var(--err);
  }
  .sub {
    display: flex;
    gap: 14px;
    margin-top: 1px;
    color: var(--text-3);
    font-size: var(--fs-sm);
    overflow: hidden;
    white-space: nowrap;
  }
  .sub span {
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .tags {
    display: flex;
    gap: 5px;
    justify-content: flex-end;
  }
  .provider {
    background: transparent;
    border: 1px solid var(--line);
  }
  .status {
    display: flex;
    align-items: center;
    gap: 7px;
    font-size: var(--fs-sm);
    color: var(--text-2);
    white-space: nowrap;
    min-width: 0;
  }
  .st-text {
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .lat {
    color: var(--text-3);
  }
  .sc {
    display: flex;
    justify-content: flex-end;
  }
  .custom {
    opacity: 0;
  }
  .row:hover .custom,
  .row.sel .custom {
    opacity: 1;
  }
  .notice {
    display: flex;
    gap: 8px;
    align-items: center;
    padding: 10px 12px;
    margin-bottom: 10px;
    border-radius: var(--r-md);
    font-size: var(--fs-sm);
  }
  .notice.err {
    background: var(--err-bg);
    color: var(--err);
  }
  .foot {
    display: flex;
    flex-wrap: wrap;
    gap: 22px;
    margin-top: 18px;
    color: var(--text-3);
    font-size: var(--fs-sm);
  }
  .foot span {
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }
  @media (max-width: 760px) {
    .row {
      grid-template-columns: 30px minmax(0, 1fr) 110px 28px;
    }
    .tags,
    .sc {
      display: none;
    }
  }
</style>
