<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'
import MarkdownIt from 'markdown-it'
import { escapeHTML, highlightCode, normalizeCodeLanguage } from '@/utils/codeHighlight'

const props = withDefaults(defineProps<{
  content: string
  streaming?: boolean
}>(), {
  streaming: false,
})

const renderer = new MarkdownIt({ html: false, linkify: true, breaks: true })

const defaultLinkOpen = renderer.renderer.rules.link_open || ((tokens, idx, options, _env, self) => self.renderToken(tokens, idx, options))
renderer.renderer.rules.link_open = (tokens, idx, options, env, self) => {
  const token = tokens[idx]
  const href = String(token?.attrGet('href') ?? '')
  if (token && /^https?:\/\//i.test(href)) {
    token.attrSet('target', '_blank')
    token.attrSet('rel', 'noopener noreferrer')
  }
  return defaultLinkOpen(tokens, idx, options, env, self)
}

renderer.renderer.rules.fence = (tokens, idx) => {
  const token = tokens[idx]
  if (!token) return ''
  const info = token.info ? token.info.trim() : ''
  const rawLang = info.split(/\s+/)[0] || ''
  const normalizedLang = normalizeCodeLanguage(rawLang)
  const displayLang = rawLang || 'text'
  const highlighted = highlightCode(token.content, normalizedLang)
  return `<div class="md-code-block"><div class="md-code-header"><span class="md-code-lang">${escapeHTML(displayLang)}</span><button type="button" class="md-code-copy" data-copy-code>复制</button></div><pre><code class="language-${escapeHTML(normalizedLang || 'text')}">${highlighted}</code></pre></div>`
}

const rendered = ref(renderer.render(props.content))
let throttleTimer: ReturnType<typeof setTimeout> | null = null
let lastRenderAt = Date.now()

function renderNow() {
  if (throttleTimer) {
    clearTimeout(throttleTimer)
    throttleTimer = null
  }
  rendered.value = renderer.render(props.content)
  lastRenderAt = Date.now()
}

watch(() => [props.content, props.streaming] as const, ([, isStreaming], old) => {
  const wasStreaming = old?.[1]
  if (!isStreaming || (wasStreaming && !isStreaming)) {
    renderNow()
    return
  }
  const elapsed = Date.now() - lastRenderAt
  if (elapsed >= 50) {
    renderNow()
  } else if (!throttleTimer) {
    throttleTimer = setTimeout(renderNow, 50 - elapsed)
  }
})

async function handleClick(event: MouseEvent) {
  const target = event.target as HTMLElement | null
  const button = target?.closest<HTMLButtonElement>('[data-copy-code]')
  if (!button) return
  const block = button.closest('.md-code-block')
  const codeText = block?.querySelector('pre > code')?.textContent ?? ''
  if (!codeText) return
  try {
    await navigator.clipboard.writeText(codeText)
    button.textContent = '已复制'
    button.dataset.copied = 'true'
    setTimeout(() => {
      if (button.isConnected) {
        button.textContent = '复制'
        delete button.dataset.copied
      }
    }, 1500)
  } catch {
    button.textContent = '复制失败'
    setTimeout(() => {
      if (button.isConnected) button.textContent = '复制'
    }, 1500)
  }
}

onBeforeUnmount(() => {
  if (throttleTimer) clearTimeout(throttleTimer)
})
</script>

<template>
  <div class="assistant-markdown" v-html="rendered" @click="handleClick" />
</template>

<style>
.assistant-markdown { color: var(--mf-text); line-height: 1.8; overflow-wrap: anywhere; font-size: 15px; }
.assistant-markdown > :first-child { margin-top: 0; }
.assistant-markdown > :last-child { margin-bottom: 0; }
.assistant-markdown p { margin: 0 0 1em; }
.assistant-markdown h1, .assistant-markdown h2, .assistant-markdown h3 { line-height: 1.5; margin: 1.4em 0 .7em; font-weight: 650; }
.assistant-markdown h1 { font-size: 1.45em; }
.assistant-markdown h2 { font-size: 1.25em; }
.assistant-markdown h3 { font-size: 1.1em; }
.assistant-markdown .md-code-block { margin: 1em 0; border: 1px solid var(--mf-border); border-radius: 10px; overflow: hidden; background: var(--mf-surface-muted, #f4f5f6); }
.assistant-markdown .md-code-header { display: flex; align-items: center; justify-content: space-between; padding: 6px 14px; border-bottom: 1px solid var(--mf-border); font-size: 12px; color: var(--mf-text-muted); }
.assistant-markdown .md-code-lang { font-family: var(--mf-font-mono, ui-monospace, SFMono-Regular, Consolas, monospace); text-transform: lowercase; }
.assistant-markdown .md-code-copy { border: 1px solid var(--mf-border); background: var(--mf-surface); color: var(--mf-text-muted); border-radius: 6px; padding: 2px 9px; font-size: 12px; cursor: pointer; line-height: 1.5; transition: color 140ms ease, border-color 140ms ease; }
.assistant-markdown .md-code-copy:hover { color: var(--mf-text); border-color: var(--mf-border-strong); }
.assistant-markdown .md-code-copy[data-copied='true'] { color: var(--mf-success, #047857); border-color: var(--mf-success-border); }
.assistant-markdown .md-code-block pre { margin: 0; border: 0; border-radius: 0; padding: 14px 16px; background: transparent; overflow-x: auto; white-space: pre; line-height: 1.65; }
.assistant-markdown pre { background: var(--mf-surface-muted, #f4f5f6); border: 1px solid var(--mf-border); padding: 14px 16px; border-radius: 10px; overflow-x: auto; white-space: pre; line-height: 1.65; }
.assistant-markdown code { font-family: var(--mf-font-mono, ui-monospace, SFMono-Regular, Consolas, monospace); font-size: .88em; }
.assistant-markdown :not(pre) > code { padding: 2px 5px; border-radius: 4px; background: var(--mf-surface-muted, #f4f5f6); }
.assistant-markdown .hl-keyword { color: #7c3aed; font-weight: 500; }
.assistant-markdown .hl-string { color: #047857; }
.assistant-markdown .hl-comment { color: var(--mf-text-muted); font-style: italic; }
.assistant-markdown .hl-number, .assistant-markdown .hl-literal { color: #c2410c; }
.assistant-markdown .hl-attr, .assistant-markdown .hl-tag { color: #1d4ed8; }
body[data-theme='dark'] .assistant-markdown .hl-keyword { color: #c4b5fd; }
body[data-theme='dark'] .assistant-markdown .hl-string { color: #6ee7b7; }
body[data-theme='dark'] .assistant-markdown .hl-number, body[data-theme='dark'] .assistant-markdown .hl-literal { color: #fdba74; }
body[data-theme='dark'] .assistant-markdown .hl-attr, body[data-theme='dark'] .assistant-markdown .hl-tag { color: #93c5fd; }
.assistant-markdown blockquote { margin-left: 0; padding-left: 16px; border-left: 3px solid var(--mf-border); color: var(--mf-text-muted); }
.assistant-markdown table { display: block; max-width: 100%; overflow-x: auto; border-collapse: collapse; font-size: 13px; }
.assistant-markdown th, .assistant-markdown td { border: 1px solid var(--mf-border); padding: 8px 12px; text-align: left; }
.assistant-markdown a { color: var(--mf-accent, var(--mf-primary)); text-decoration: underline; text-underline-offset: 3px; }
.assistant-markdown img { max-width: 100%; height: auto; border-radius: 8px; }
@media (max-width: 799px) {
  .assistant-markdown ul, .assistant-markdown ol { padding-inline-start: 20px; }
}
</style>
