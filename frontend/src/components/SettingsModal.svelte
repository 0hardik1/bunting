<script lang="ts">
  import Flag from './Flag.svelte'
  import Icon from './Icon.svelte'
  import InsightsSettings from './insights/InsightsSettings.svelte'
  import { app } from '../lib/state.svelte'

  const sections = [
    { id: 'general', label: 'General', icon: 'gear' },
    { id: 'kubeconfig', label: 'Kubeconfig', icon: 'file' },
    { id: 'contexts', label: 'Contexts', icon: 'flag' },
    { id: 'insights', label: 'Insights', icon: 'bulb' },
    { id: 'logs', label: 'Logs', icon: 'logs' },
    { id: 'shortcuts', label: 'Shortcuts', icon: 'keyboard' },
  ]

  let newPath = $state('')

  function set<K extends keyof typeof app.settings>(k: K, v: (typeof app.settings)[K]) {
    app.settings[k] = v
    app.saveSettings()
  }

  function addPath() {
    const p = newPath.trim()
    if (!p) return
    set('kubeconfigPaths', [...app.settings.kubeconfigPaths.filter((x) => x !== p), p])
    newPath = ''
    setTimeout(() => app.loadContexts(), 300)
  }

  function removePath(p: string) {
    set(
      'kubeconfigPaths',
      app.settings.kubeconfigPaths.filter((x) => x !== p),
    )
    setTimeout(() => app.loadContexts(), 300)
  }

  const shortcuts: [string, string][] = [
    ['⌘K', 'Search objects, kinds, contexts and actions'],
    ['⌘E', 'Switch context'],
    ['⌘1 … ⌘9', 'Open a recent context'],
    ['⌘0', 'Show all contexts'],
    ['⌘[  ⌘]', 'Back and forward'],
    ['/', 'Filter the list'],
    ['↑ ↓  ↵', 'Move in a list and open'],
    ['⌘F', 'Find in YAML'],
    ['⌘,', 'Settings'],
    ['Esc', 'Close a dialog or clear a filter'],
  ]

  function onKey(e: KeyboardEvent) {
    if (e.key === 'Escape' && !app.customizing) app.settingsOpen = false
  }
</script>

<svelte:window onkeydown={onKey} />

<div class="scrim" role="presentation" onclick={() => (app.settingsOpen = false)}></div>
<div class="dlg" role="dialog" aria-label="Settings">
  <header>
    <h2>Settings</h2>
    <button class="icon-btn" title="Close" onclick={() => (app.settingsOpen = false)}><Icon name="x" /></button>
  </header>
  <div class="cols">
    <nav>
      {#each sections as s (s.id)}
        <button class="nav" class:on={app.settingsSection === s.id} onclick={() => (app.settingsSection = s.id)}>
          <Icon name={s.icon} size={15} />{s.label}
        </button>
      {/each}
    </nav>
    <div class="content">
      {#if app.settingsSection === 'general'}
        <div class="opt">
          <div><strong>Appearance</strong><p>System follows the macOS setting.</p></div>
          <div class="seg">
            {#each [['system', 'System'], ['dark', 'Dark'], ['light', 'Light']] as [v, l] (v)}
              <button class:on={app.settings.theme === v} onclick={() => set('theme', v as any)}>{l}</button>
            {/each}
          </div>
        </div>
        <div class="opt">
          <div><strong>When Bunting starts</strong><p>Open the context list, or connect again to the last context.</p></div>
          <div class="seg">
            <button class:on={app.settings.startup === 'picker'} onclick={() => set('startup', 'picker')}>Context list</button>
            <button class:on={app.settings.startup === 'last'} onclick={() => set('startup', 'last')}>Last context</button>
          </div>
        </div>
        <div class="opt">
          <div><strong>Explain each kind</strong><p>Show a short explanation of the kind above each list.</p></div>
          <input type="checkbox" aria-label="Explain each kind" checked={app.settings.kindNotes} onchange={(e) => set('kindNotes', e.currentTarget.checked)} />
        </div>
        <div class="about">
          <p><strong>Bunting is read-only.</strong> It lists, watches and reads objects and logs. It does not create, change or delete anything in your clusters, and it never writes to your kubeconfig files.</p>
          <p>Settings are stored in <span class="mono">~/Library/Application Support/Bunting/settings.json</span>.</p>
        </div>
      {:else if app.settingsSection === 'kubeconfig'}
        <h3>Files that Bunting reads</h3>
        <p class="muted">Bunting uses the <span class="mono">KUBECONFIG</span> variable from your login shell, or <span class="mono">~/.kube/config</span>, and the extra files below.</p>
        <ul class="files">
          {#each app.files as f (f)}
            <li class="mono">{f}</li>
          {:else}
            <li class="muted">No file found.</li>
          {/each}
        </ul>
        <h3>Extra files</h3>
        {#each app.settings.kubeconfigPaths as p (p)}
          <div class="pathrow">
            <span class="mono">{p}</span>
            <button class="icon-btn" title="Remove" onclick={() => removePath(p)}><Icon name="x" size={14} /></button>
          </div>
        {/each}
        <div class="add">
          <span class="field"><input bind:value={newPath} placeholder="~/clusters/staging.yaml" spellcheck="false" onkeydown={(e) => e.key === 'Enter' && addPath()} /></span>
          <button class="btn" onclick={addPath}>Add file</button>
        </div>
        {#if app.contextsError}<p class="tone-err">{app.contextsError}</p>{/if}
        <p class="muted small">{app.contexts.length} contexts found.</p>
      {:else if app.settingsSection === 'contexts'}
        <p class="muted">Give contexts a display name, a flag and tags. Mark production contexts so that they are easy to recognize.</p>
        <div class="ctxs">
          {#each app.contexts as c (c.name)}
            <div class="ctx">
              <Flag spec={app.flag(c.name)} size={24} production={app.isProduction(c.name)} />
              <span class="cn">{app.displayName(c.name)}{#if app.prefs(c.name)?.alias}<span class="muted"> {c.name}</span>{/if}</span>
              {#each app.prefs(c.name)?.tags ?? [] as t (t)}<span class="chip">{t}</span>{/each}
              <button class="btn ghost" onclick={() => (app.customizing = c.name)}><Icon name="palette" size={14} />Customize</button>
            </div>
          {/each}
        </div>
      {:else if app.settingsSection === 'insights'}
        <InsightsSettings />
      {:else if app.settingsSection === 'logs'}
        <div class="opt">
          <div><strong>Lines to load</strong><p>How many lines from the end Bunting loads first.</p></div>
          <div class="seg">
            {#each [100, 500, 1000, 5000] as n (n)}
              <button class:on={app.settings.logTail === n} onclick={() => set('logTail', n)}>{n.toLocaleString()}</button>
            {/each}
          </div>
        </div>
        <div class="opt">
          <div><strong>Wrap long lines</strong></div>
          <input type="checkbox" checked={app.settings.logWrap} onchange={(e) => set('logWrap', e.currentTarget.checked)} />
        </div>
        <div class="opt">
          <div><strong>Show timestamps</strong><p>The kubelet adds a timestamp to each line. Bunting shows it in your local time.</p></div>
          <input type="checkbox" checked={app.settings.logTimestamps} onchange={(e) => set('logTimestamps', e.currentTarget.checked)} />
        </div>
        <div class="opt">
          <div>
            <strong>Format</strong>
            <p>Compact shows one short line for each log line. Expanded shows all fields of each line. Raw shows the lines as the container wrote them.</p>
          </div>
          <div class="seg">
            {#each [['compact', 'Compact'], ['expanded', 'Expanded'], ['raw', 'Raw']] as const as [v, label] (v)}
              <button class:on={(app.settings.logFormat ?? 'compact') === v} onclick={() => set('logFormat', v)}>{label}</button>
            {/each}
          </div>
        </div>
        <div class="about">
          <p>Bunting reads JSON logs (zap, logrus, pino, slog, ECS), logfmt, klog and HTTP access logs. In compact format, a line shows the level, the message and a few short fields, also when the line is a large JSON document. Click a line to open it: you see all fields as a tree, and you can filter the log by a value.</p>
        </div>
      {:else}
        <table class="mtable">
          <tbody>
            {#each shortcuts as [k, d] (k)}
              <tr><td class="k"><span class="kbd">{k}</span></td><td>{d}</td></tr>
            {/each}
          </tbody>
        </table>
      {/if}
    </div>
  </div>
</div>

<style>
  .scrim {
    position: fixed;
    inset: 0;
    background: var(--scrim);
    z-index: 65;
  }
  .dlg {
    position: fixed;
    top: 50%;
    left: 50%;
    transform: translate(-50%, -50%);
    width: min(860px, calc(100vw - 40px));
    height: min(640px, calc(100vh - 60px));
    display: flex;
    flex-direction: column;
    background: var(--surface);
    border-radius: 14px;
    box-shadow: var(--shadow-pop);
    z-index: 66;
    --flag-ring: var(--surface);
  }
  header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 14px 16px 12px 20px;
    border-bottom: 1px solid var(--line-soft);
  }
  h2 {
    margin: 0;
    font-size: var(--fs-lg);
    font-weight: 620;
  }
  .cols {
    flex: 1;
    min-height: 0;
    display: grid;
    grid-template-columns: 190px 1fr;
  }
  nav {
    padding: 10px;
    border-right: 1px solid var(--line-soft);
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .nav {
    display: flex;
    align-items: center;
    gap: 9px;
    height: 32px;
    padding: 0 10px;
    border-radius: 7px;
    color: var(--text-2);
    text-align: left;
  }
  .nav:hover {
    background: var(--hover);
    color: var(--text);
  }
  .nav.on {
    background: var(--surface-2);
    color: var(--text);
    font-weight: 560;
  }
  .content {
    overflow-y: auto;
    /* A long section has a scroll bar. Without its space, a switch at the
       top moves when the section becomes short. */
    scrollbar-gutter: stable;
    padding: 16px 22px 24px;
  }
  .opt {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 24px;
    padding: 12px 0;
    border-bottom: 1px solid var(--line-soft);
  }
  .opt p {
    margin: 2px 0 0;
    color: var(--text-3);
    font-size: var(--fs-sm);
  }
  .seg {
    display: inline-flex;
    padding: 2px;
    border-radius: var(--r-md);
    background: var(--bg);
    border: 1px solid var(--line);
    flex: none;
  }
  .seg button {
    height: 26px;
    padding: 0 11px;
    border-radius: 5px;
    color: var(--text-2);
    font-weight: 500;
  }
  .seg button.on {
    background: var(--surface-3);
    color: var(--text);
  }
  .about {
    margin-top: 18px;
    color: var(--text-2);
    font-size: var(--fs-sm);
    max-width: 62ch;
  }
  h3 {
    margin: 4px 0 6px;
    font-size: var(--fs-md);
    font-weight: 620;
  }
  .files {
    margin: 8px 0 20px;
    padding-left: 18px;
  }
  .files li {
    font-size: 12px;
    padding: 2px 0;
  }
  .pathrow {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 4px 0;
  }
  .add {
    display: flex;
    gap: 8px;
    margin-top: 8px;
  }
  .add .field {
    flex: 1;
    background: var(--bg);
  }
  .small {
    font-size: var(--fs-sm);
  }
  .ctxs {
    display: flex;
    flex-direction: column;
    margin-top: 10px;
  }
  .ctx {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 8px 0;
    border-bottom: 1px solid var(--line-soft);
  }
  .cn {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-weight: 500;
  }
  .k {
    width: 130px;
  }
</style>
