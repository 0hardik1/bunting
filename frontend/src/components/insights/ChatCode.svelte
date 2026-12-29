<script lang="ts">
  import Icon from '../Icon.svelte'
  import { copyText } from '../../lib/api'

  // A block of code in an answer. Bunting never runs it.
  let { text, lang = '', open = false }: { text: string; lang?: string; open?: boolean } = $props()

  // The user must see all of a command before the use, so a command wraps.
  // A block with no language can also be a command. Other code keeps its
  // lines, because the indentation of YAML has a meaning, but not if a long
  // space moves the end of a line out of the view.
  let shell = $derived(/^(|sh|bash|zsh|shell|fish|console|shell-session|terminal|te?xt|plain|plaintext)$/i.test(lang) || /\S[ \t]{30,}\S/.test(text))
  // The browser breaks a line after a hyphen, and "--limits" then has its
  // hyphens on one line and its name on the next line. With each word in
  // its own box, a line breaks only at a space.
  let words = $derived(shell && text.length < 5000 ? text.split(/(\s+)/) : [text])

  let copied = $state(false)
  function copy() {
    copyText(text)
    copied = true
    setTimeout(() => (copied = false), 1200)
  }
</script>

<div class="code">
  <div class="head">
    <span class="lang">{lang || 'text'}</span>
    <button onclick={copy} disabled={open || !text}><Icon name={copied ? 'check' : 'copy'} size={12} />{copied ? 'Copied' : 'Copy'}</button>
  </div>
  <pre class="selectable" class:shell>{#each words as w, i (i)}{#if shell && i % 2 === 0}<span>{w}</span>{:else}{w}{/if}{/each}</pre>
</div>

<style>
  .code {
    border: 1px solid var(--line);
    border-radius: var(--r-md);
    background: var(--surface);
  }
  .head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    height: 26px;
    padding: 0 4px 0 10px;
    border-bottom: 1px solid var(--line-soft);
    color: var(--text-3);
    font-size: var(--fs-xs);
  }
  .lang {
    font-family: var(--font-mono);
  }
  .head button {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    height: 20px;
    padding: 0 6px;
    border-radius: 4px;
    color: var(--text-2);
  }
  .head button:hover:not(:disabled) {
    background: var(--hover-2);
    color: var(--text);
  }
  .head button:disabled {
    opacity: 0.4;
  }
  pre {
    margin: 0;
    padding: 8px 10px 0;
    /* The space of the scroll bar is always there and is the space at the
       bottom. With auto, WebKit does not make the box higher when the bar
       appears, and the bar covers what comes next. */
    overflow-x: scroll;
    font-family: var(--font-mono);
    font-size: 11.5px;
    line-height: 1.55;
    white-space: pre;
    tab-size: 2;
  }
  pre.shell {
    padding-bottom: 9px;
    overflow-x: visible;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  pre span {
    display: inline-block;
    max-width: 100%;
    vertical-align: top;
  }
</style>
