<script lang="ts">
  import { onMount, tick, untrack } from 'svelte'
  import Icon from '../Icon.svelte'
  import ChatAnswer from './ChatAnswer.svelte'
  import { MODELS, modelLabel } from './SettingsModel.svelte'
  import { insights, MAX_ATTACHMENTS } from '../../lib/insights.svelte'
  import { parseMarkdown, plainText } from '../../lib/markdown'
  import { app } from '../../lib/state.svelte'
  import type { ChatAttachment } from '../../lib/types'

  let { ctx }: { ctx: string } = $props()

  $effect.pre(() => {
    // The first look at the panel makes the conversation.
    const c = ctx
    untrack(() => insights.chat(c))
  })
  let chat = $derived(insights.chats[ctx])
  let entries = $derived(chat?.entries ?? [])
  let busy = $derived(!!chat?.busy)
  let name = $derived(app.displayName(ctx))
  let logs = $derived(insights.cluster(ctx).logs)
  let on = $derived(insights.aiOn(ctx))

  onMount(() => {
    if (!insights.ai) insights.loadAI()
  })
  // Why a question cannot get an answer now.
  let problem = $derived.by(() => {
    const ai = insights.ai
    if (!on) return `The AI is off for ${name}.`
    if (!ai) return ''
    if (!ai.available) return 'Bunting did not find Claude Code on this Mac.'
    if (app.settings.insights.auth === 'apiKey') return ai.hasApiKey ? '' : 'There is no ANTHROPIC_API_KEY in your login shell.'
    return ai.signedIn ? '' : 'Claude Code is not signed in.'
  })

  // With something selected, the questions are about it.
  let starters = $derived(
    chat?.attachments.length
      ? ['What is wrong here?', 'What is the probable cause?', 'How do I fix it?']
      : ['What should I fix first?', 'What changed in the last hour?', 'Which pods use much more memory than they request?', 'Can I drain a node now?'],
  )

  // ---- send ----
  function send(text = '') {
    if (busy || !on) return
    follow = true
    insights.send(ctx, text)
    said = ''
    input?.focus()
  }

  // Send the last question again. The failed answer goes away. What the
  // user selected for the next question stays.
  function retry() {
    if (!chat || chat.busy) return
    const q = chat.entries.at(-2)
    if (q?.role !== 'user') return
    chat.entries.splice(-2)
    const next = chat.attachments
    chat.attachments = q.attachments ?? []
    send(q.text)
    chat.attachments = next
  }

  function stop() {
    insights.stop(ctx)
    input?.focus()
  }

  function clear() {
    insights.clear(ctx)
    follow = true
    said = ''
    input?.focus()
  }

  function onInputKey(e: KeyboardEvent) {
    // Enter also ends the composition of a Japanese or Chinese word. WebKit
    // then sends the key after the end of the composition, with code 229.
    if (e.key !== 'Enter' || e.shiftKey || e.isComposing || e.keyCode === 229) return
    e.preventDefault()
    send()
  }

  function onWindowKey(e: KeyboardEvent) {
    if (e.key !== 'Escape' || !busy || e.defaultPrevented || e.isComposing) return
    if (app.settingsOpen || app.paletteOpen || app.switcherOpen || app.customizing) return
    e.preventDefault()
    stop()
  }

  // ---- the text field ----
  let input: HTMLTextAreaElement | undefined = $state()
  $effect(() => {
    chat?.draft
    if (!input) return
    input.style.height = 'auto'
    input.style.height = `${input.scrollHeight}px`
  })

  // Only a new number moves the focus. When the user comes back to a page
  // with an open chat, the focus stays where it is.
  $effect(() => {
    const n = insights.chatFocus
    if (n === focused || !input) return
    focused = n
    tick().then(() => input?.focus())
  })

  // ---- scroll ----
  let scroller: HTMLDivElement | undefined = $state()
  let body: HTMLDivElement | undefined = $state()
  let follow = $state(true)
  // Text arrived below the visible part.
  let below = $state(false)
  let lastTop = 0

  function toEnd() {
    follow = true
    below = false
    if (scroller) scroller.scrollTop = scroller.scrollHeight
  }

  function onScroll() {
    if (!scroller) return
    const { scrollTop, scrollHeight, clientHeight } = scroller
    const left = scrollHeight - clientHeight - scrollTop
    if (left < 8) {
      follow = true
      below = false
    } else if (scrollTop < lastTop) follow = false
    lastTop = scrollTop
  }

  $effect(() => {
    if (!body || !scroller) return
    let height = 0
    const ro = new ResizeObserver(() => {
      const h = body!.offsetHeight
      const grew = h > height
      height = h
      if (follow) scroller!.scrollTop = scroller!.scrollHeight
      else if (grew && untrack(() => busy)) below = true
    })
    // The size of the scroller changes when the text field grows.
    ro.observe(body)
    ro.observe(scroller)
    return () => ro.disconnect()
  })

  // ---- screen reader ----
  // The answer grows with each word, and a live region would read each
  // change. This text changes only at the start and at the end.
  let said = $state('')
  let wasBusy = false
  let wasId = ''
  $effect(() => {
    const now = busy
    const id = chat?.id ?? ''
    untrack(() => {
      // The end of an answer in another conversation is no news here.
      if (id !== wasId) said = ''
      else if (now && !wasBusy) said = 'The AI works on the answer.'
      else if (!now && wasBusy) {
        const last = entries.at(-1)
        said = last?.stopped ? 'You stopped the answer.' : last?.error ? '' : `Answer: ${plainText(parseMarkdown(last?.text ?? '').blocks)}`
      }
      wasBusy = now
      wasId = id
    })
  })

  // ---- the model ----
  let model = $derived(app.settings.insights.chatModel)
  function setModel(v: string) {
    if (v === OTHER) return insights.openSettings(ctx)
    app.settings.insights.chatModel = v
    app.saveSettings()
  }
</script>

<script lang="ts" module>
  const OTHER = '(other)'
  // The last value of insights.chatFocus that moved the focus.
  let focused = 0
</script>

<svelte:window onkeydown={onWindowKey} />

{#snippet chip(a: ChatAttachment, onremove?: () => void)}
  <span class="att" title={a.text}>
    <Icon name="link" size={11} /><span class="att-l">{a.label}</span>
    {#if onremove}<button aria-label="Remove {a.label}" title="Remove" onclick={onremove}><Icon name="x" size={11} stroke={2} /></button>{/if}
  </span>
{/snippet}

<div class="chat">
  <header>
    <h2 title="Ask about {name}">Ask about {name}</h2>
    <button class="icon-btn" title="New conversation" aria-label="New conversation" disabled={!entries.length} onclick={clear}><Icon name="plus" size={15} /></button>
    <button class="icon-btn" title="Close the chat" aria-label="Close the chat" onclick={() => (insights.chatOpen = false)}><Icon name="x" size={15} /></button>
  </header>

  <div class="view">
    <div
      class="scroll"
      bind:this={scroller}
      onscroll={onScroll}
      onwheel={(e) => {
        // At once: the next part of the answer must not pull the user back.
        if (e.deltaY < 0 && scroller && scroller.scrollHeight > scroller.clientHeight) follow = false
      }}>
      <div class="body" bind:this={body}>
        {#if !entries.length}
          <div class="start">
            <p class="can">The AI reads this cluster and cannot change it.</p>
            <p class="logs">
              {logs ? 'It can read the logs of pods.' : 'It cannot read logs.'}
              <button class="linkish" onclick={() => insights.openSettings(ctx)}>{logs ? 'Change' : 'Permit logs'}</button>
            </p>
            {#if problem}
              <div class="problem">
                <Icon name="alert" size={15} /><span>{problem}</span>
                <button class="btn" onclick={() => insights.openSettings(ctx)}>Open settings</button>
              </div>
            {:else}
              <div class="starters">
                {#each starters as q (q)}<button onclick={() => send(q)}><span>{q}</span><Icon name="arrow-right" size={13} /></button>{/each}
              </div>
            {/if}
          </div>
        {/if}
        {#each entries as e, i (i)}
          {#if e.role === 'user'}
            <div class="user" class:first={i === 0}>
              <span class="sr">You asked:</span>
              {#if e.attachments?.length}<div class="atts">{#each e.attachments as a, k (k)}{@render chip(a)}{/each}</div>{/if}
              <div class="q selectable">{e.text}</div>
            </div>
          {:else}
            <ChatAnswer entry={e} {ctx} busy={busy && i === entries.length - 1} onretry={!busy && i === entries.length - 1 ? retry : undefined} />
          {/if}
        {/each}
      </div>
    </div>
    {#if below}<button class="below" onclick={toEnd}><Icon name="chevron-down" size={13} />New text below</button>{/if}
  </div>

  <div class="ask">
    {#if chat?.attachments.length}
      <div class="atts">{#each chat.attachments as a, i (a)}{@render chip(a, () => chat.attachments.splice(i, 1))}{/each}</div>
      {#if chat.full && chat.attachments.length >= MAX_ATTACHMENTS}
        <p class="full" role="status">A question can have {MAX_ATTACHMENTS} objects. Remove one before you add another.</p>
      {/if}
    {/if}
    {#if chat}
      <!-- A click on the free part of the box goes to the text field. -->
      <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
      <div class="box" onclick={(e) => e.target === e.currentTarget && input?.focus()}>
        <textarea
          bind:this={input}
          bind:value={chat.draft}
          rows="1"
          aria-label="Your question about {name}"
          placeholder={entries.length ? 'Ask another question' : 'Ask a question'}
          disabled={!on}
          onkeydown={onInputKey}></textarea>
        <div class="tools">
          <label class="mdl" title="The model for the chat">
            <select aria-label="Model" value={model} onchange={(e) => {
              setModel(e.currentTarget.value)
              e.currentTarget.value = app.settings.insights.chatModel
            }}>
              {#each MODELS as m (m.value)}<option value={m.value}>{m.label}</option>{/each}
              {#if !MODELS.some((m) => m.value === model)}<option value={model}>{modelLabel(model)}</option>{/if}
              <option value={OTHER}>Other...</option>
            </select>
            <Icon name="chevron-down" size={11} />
          </label>
          {#if busy}
            <button class="go stop" title="Stop (Esc)" aria-label="Stop the answer" onclick={stop}><Icon name="stop" size={16} /></button>
          {:else}
            <button class="go" title="Send (Enter)" aria-label="Send the question" disabled={!on || !chat.draft.trim()} onclick={() => send()}><Icon name="send" size={15} stroke={2} /></button>
          {/if}
        </div>
      </div>
    {/if}
    <p class="care">AI can be wrong. Read a command before you run it.</p>
  </div>

  <div class="sr" aria-live="polite">{said}</div>
</div>

<style>
  .chat {
    position: relative;
    height: 100%;
    min-height: 0;
    display: flex;
    flex-direction: column;
  }
  header {
    flex: none;
    display: flex;
    align-items: center;
    gap: 2px;
    height: 44px;
    padding: 0 8px 0 16px;
    border-bottom: 1px solid var(--line-soft);
  }
  h2 {
    flex: 1;
    min-width: 0;
    margin: 0;
    font-size: var(--fs-md);
    font-weight: 600;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .view {
    position: relative;
    flex: 1;
    min-height: 0;
    display: flex;
  }
  .scroll {
    flex: 1;
    min-width: 0;
    overflow-x: hidden;
    overflow-y: auto;
    /* The view does its own work to stay at the end or in place. */
    overflow-anchor: none;
  }
  .body {
    display: flex;
    flex-direction: column;
    min-height: 100%;
    padding: 14px 16px 18px;
  }
  .start {
    margin-top: auto;
    display: flex;
    flex-direction: column;
  }
  .start p {
    margin: 0;
  }
  .can {
    font-size: var(--fs-lg);
    font-weight: 560;
    text-wrap: balance;
  }
  .logs {
    padding-top: 3px;
    color: var(--text-2);
  }
  .logs button {
    margin-left: 3px;
  }
  .starters {
    display: flex;
    flex-direction: column;
    margin: 16px -8px -6px;
  }
  .starters button {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 7px 8px;
    border-radius: var(--r-md);
    color: var(--text-2);
    text-align: left;
  }
  .starters button + button {
    margin-top: 1px;
  }
  .starters span {
    flex: 1;
  }
  .starters :global(.icon) {
    color: var(--text-3);
  }
  .starters button:hover {
    background: var(--hover-2);
    color: var(--text);
  }
  .problem {
    display: flex;
    align-items: center;
    gap: 9px;
    margin-top: 14px;
    padding: 8px 8px 8px 11px;
    border-radius: var(--r-md);
    background: var(--warn-bg);
  }
  .problem span {
    flex: 1;
  }
  .problem > :global(.icon) {
    color: var(--warn);
  }
  .user {
    align-self: flex-end;
    max-width: 88%;
    margin: 22px 0 12px;
    padding: 7px 11px 8px;
    border-radius: 10px;
    background: var(--surface-2);
    overflow-wrap: anywhere;
  }
  .user .q {
    white-space: pre-wrap;
  }
  .user.first {
    margin-top: 0;
  }
  .atts {
    display: flex;
    flex-wrap: wrap;
    gap: 5px;
  }
  .user .atts {
    margin-bottom: 6px;
  }
  .att {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    max-width: 100%;
    height: 22px;
    padding: 0 8px 0 7px;
    border-radius: 5px;
    background: var(--surface-2);
    color: var(--text-2);
    font-size: var(--fs-sm);
  }
  .user .att {
    background: var(--surface-3);
  }
  .att > :global(.icon) {
    color: var(--text-3);
  }
  .att-l {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .att button {
    display: grid;
    place-items: center;
    width: 16px;
    height: 16px;
    margin-right: -4px;
    border-radius: 4px;
    color: var(--text-3);
  }
  .att button:hover {
    background: var(--hover-2);
    color: var(--text);
  }
  .below {
    position: absolute;
    bottom: 10px;
    left: 50%;
    transform: translateX(-50%);
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 26px;
    padding: 0 11px 0 8px;
    border-radius: 13px;
    background: var(--surface-3);
    border: 1px solid var(--line);
    font-size: var(--fs-sm);
    font-weight: 500;
    box-shadow: 0 4px 14px rgba(0, 0, 0, 0.18);
  }
  .below:hover {
    background: var(--surface-2);
  }
  .ask {
    flex: none;
    padding: 0 12px 9px;
  }
  .ask .atts {
    margin-bottom: 7px;
  }
  .box {
    border-radius: 10px;
    background: var(--surface);
    border: 1px solid var(--line);
    cursor: text;
  }
  .box:focus-within {
    border-color: var(--accent);
  }
  textarea {
    display: block;
    width: 100%;
    /* 8 lines. */
    max-height: calc(8 * 1.45em + 14px);
    padding: 9px 12px 3px;
    border: 0;
    background: none;
    resize: none;
    line-height: 1.45;
    outline: none;
    user-select: text;
    -webkit-user-select: text;
  }
  textarea:focus-visible {
    box-shadow: none;
  }
  textarea::placeholder {
    color: var(--text-3);
  }
  .tools {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 0 6px 6px 5px;
    cursor: default;
  }
  .mdl {
    position: relative;
    display: inline-flex;
    align-items: center;
    height: 24px;
    border-radius: 5px;
    color: var(--text-3);
    font-size: var(--fs-sm);
  }
  .mdl:hover {
    background: var(--hover-2);
    color: var(--text);
  }
  .mdl select {
    appearance: none;
    -webkit-appearance: none;
    height: 100%;
    max-width: 200px;
    padding: 0 21px 0 7px;
    border: 0;
    background: none;
    text-overflow: ellipsis;
  }
  .mdl :global(.icon) {
    position: absolute;
    right: 6px;
    pointer-events: none;
  }
  .go {
    display: grid;
    place-items: center;
    width: 26px;
    height: 26px;
    border-radius: 7px;
    background: var(--accent-strong);
    color: #fff;
  }
  .go:hover:not(:disabled) {
    filter: brightness(1.08);
  }
  .go:disabled {
    background: var(--surface-3);
    color: var(--text-3);
  }
  .go.stop {
    background: var(--surface-3);
    color: var(--text);
  }
  .go.stop :global(rect) {
    fill: currentColor;
  }
  .full {
    margin: 0 0 7px;
    color: var(--text-2);
    font-size: var(--fs-xs);
  }
  .care {
    margin: 7px 0 0;
    color: var(--text-3);
    font-size: var(--fs-xs);
    text-align: center;
  }
  .sr {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
    white-space: nowrap;
  }
</style>
