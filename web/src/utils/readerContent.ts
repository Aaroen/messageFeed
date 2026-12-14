import type { FeedItem } from '@/api/feed'

const readerDateFormatter = new Intl.DateTimeFormat('zh-CN', {
  timeZone: 'Asia/Taipei',
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  hourCycle: 'h23',
})

const forbiddenDetailTags = new Set([
  'applet',
  'base',
  'button',
  'embed',
  'form',
  'frame',
  'frameset',
  'iframe',
  'input',
  'link',
  'marquee',
  'math',
  'meta',
  'noscript',
  'object',
  'option',
  'plaintext',
  'script',
  'select',
  'style',
  'svg',
  'template',
  'textarea',
  'title',
  'xmp',
])

const allowedDetailAttrs = new Set([
  'href',
  'src',
  'alt',
  'title',
  'width',
  'height',
  'colspan',
  'rowspan',
  'scope',
  'align',
  'loading',
  'decoding',
  'target',
  'rel',
  'id',
  'lang',
  'dir',
  'cite',
  'datetime',
  'start',
  'reversed',
  'type',
])

const allowedURLSchemes = new Set(['http', 'https', 'mailto'])

export function escapeHTML(value: string) {
  return value
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;')
}

export function plainPreviewText(...values: Array<string | undefined>) {
  const value = values.find((item) => item?.trim())
  if (!value) {
    return ''
  }

  const input = value.trim()
  if (typeof DOMParser === 'undefined') {
    return input.replace(/\s+/g, ' ')
  }

  const documentFragment = new DOMParser().parseFromString(input, 'text/html')
  return (documentFragment.body.textContent || '').replace(/\s+/g, ' ').trim()
}

export function sanitizeDetailHTML(value: string) {
  const input = value.trim()
  if (!input || typeof DOMParser === 'undefined') {
    return fallbackSanitizeDetailHTML(input)
  }

  const documentFragment = new DOMParser().parseFromString(input, 'text/html')
  documentFragment.body.querySelectorAll('*').forEach((element) => {
    const tagName = element.tagName.toLowerCase()
    if (forbiddenDetailTags.has(tagName)) {
      element.remove()
      return
    }

    for (const attribute of Array.from(element.attributes)) {
      if (attributeIsUnsafe(attribute)) {
        element.removeAttribute(attribute.name)
      }
    }
    if (tagName === 'img') {
      if (!element.hasAttribute('loading')) element.setAttribute('loading', 'lazy')
      if (!element.hasAttribute('decoding')) element.setAttribute('decoding', 'async')
    } else if (tagName === 'a') {
      const href = (element.getAttribute('href') || '').trim()
      if (/^https?:\/\//i.test(href)) {
        element.setAttribute('target', '_blank')
        element.setAttribute('rel', 'noopener noreferrer')
      }
    }
  })
  return documentFragment.body.innerHTML.trim()
}

// 属性采用显式白名单，未列出的属性（事件、style、srcset、formaction、data-* 等）一律移除
function attributeIsUnsafe(attribute: Attr) {
  const name = attribute.name.toLowerCase()
  if (!allowedDetailAttrs.has(name)) return true
  if (name === 'href' || name === 'src') return urlValueIsUnsafe(attribute.value)
  return false
}

function urlValueIsUnsafe(value: string) {
  const normalized = value.replace(/[\u0000-\u001f\u007f\s]+/g, '').toLowerCase()
  const scheme = /^([a-z][a-z0-9+.-]*):/.exec(normalized)?.[1]
  if (!scheme) return false
  return !allowedURLSchemes.has(scheme)
}

function fallbackSanitizeDetailHTML(input: string) {
  return input
    .replace(/<script[\s\S]*?<\/script>/gi, '')
    .replace(/<style[\s\S]*?<\/style>/gi, '')
    .replace(/<\/?(?:html|head|body)[^>]*>/gi, '')
    .replace(/\s+on[a-z]+\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)/gi, '')
    .replace(/\s+(?:href|src)\s*=\s*(["'])\s*javascript:[\s\S]*?\1/gi, '')
    .replace(/\s+(?:href|src)\s*=\s*(["'])\s*data:[\s\S]*?\1/gi, '')
    .replace(/\s+(?:href|src)\s*=\s*(["'])\s*vbscript:[\s\S]*?\1/gi, '')
    .replace(/\s+style\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)/gi, '')
    .replace(/\s+formaction\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)/gi, '')
    .replace(/\s+srcset\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)/gi, '')
    .replace(/\s+data-[a-z0-9_-]+\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)/gi, '')
}

export function detailItemBodyHTML(item?: FeedItem | null) {
  const html = item?.content_html || item?.content_snippet || ''
  const source = html || `<p>${escapeHTML(item?.content_text || item?.summary || '暂无正文。')}</p>`
  return sanitizeDetailHTML(source)
}

export type DetailGestureBridgeOptions = {
  frameId: string
  metricsInitialDelay: number
  metricsSettledDelay: number
}

export type DetailDocumentOptions = {
  body: string
  dark: boolean
  gestureBridge?: DetailGestureBridgeOptions
}

const detailDocumentStyle = `
  * {
    scrollbar-width: none;
    -ms-overflow-style: none;
  }
  html {
    scrollbar-width: none;
    -ms-overflow-style: none;
    overflow: hidden;
    touch-action: pan-y;
  }
  body {
    margin: 0;
    padding: 0;
    background: transparent;
    color: #16191f;
    font: 16px/1.78 ui-sans-serif, -apple-system, BlinkMacSystemFont, "Noto Sans SC", "PingFang SC", "Microsoft YaHei", sans-serif;
    overflow-wrap: anywhere;
    overflow: hidden;
    scrollbar-width: none;
    -ms-overflow-style: none;
    touch-action: pan-y;
  }
  #messagefeed-detail-body {
    display: flow-root;
    min-height: 1px;
    overflow-wrap: anywhere;
  }
  *::-webkit-scrollbar,
  html::-webkit-scrollbar,
  body::-webkit-scrollbar {
    width: 0;
    height: 0;
    display: none;
  }
  h1, h2, h3, h4, h5, h6 {
    margin: 1.5em 0 0.6em;
    line-height: 1.38;
    font-weight: 680;
    color: #111827;
  }
  h1 { font-size: 1.45em; }
  h2 { font-size: 1.28em; }
  h3 { font-size: 1.14em; }
  p { margin: 0 0 1.05em; }
  ul, ol { margin: 0.7em 0 1.1em; padding-left: 1.5em; }
  li { margin: 0.35em 0; }
  hr { margin: 1.6em 0; border: 0; border-top: 1px solid rgba(15, 23, 42, 0.12); }
  img, video, iframe {
    max-width: 100%;
    height: auto;
    border-radius: 8px;
  }
  figure { margin: 1.2em 0; }
  figcaption { margin-top: 0.5em; color: #5a6270; font-size: 0.875em; text-align: center; }
  pre, code {
    font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", monospace;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  pre {
    margin: 1.1em 0;
    padding: 14px 16px;
    border: 1px solid rgba(15, 23, 42, 0.1);
    border-radius: 10px;
    background: #eceef2;
    font-size: 0.875em;
    line-height: 1.62;
  }
  :not(pre) > code {
    padding: 2px 6px;
    border-radius: 5px;
    background: #eceef2;
    font-size: 0.9em;
  }
  a {
    color: #2563eb;
    text-underline-offset: 3px;
  }
  blockquote {
    margin: 1.1em 0;
    padding: 0.25em 0 0.25em 1em;
    border-left: 3px solid rgba(37, 99, 235, 0.4);
    color: #5a6270;
  }
  table {
    width: 100%;
    margin: 1.2em 0;
    border-collapse: collapse;
    font-size: 0.92em;
  }
  th, td {
    padding: 8px 10px;
    border: 1px solid rgba(15, 23, 42, 0.12);
    text-align: left;
  }
  th {
    background: #eceef2;
    font-weight: 640;
  }
  html[data-theme="dark"] body { color: #f5f5f5; background: transparent; }
  html[data-theme="dark"] h1,
  html[data-theme="dark"] h2,
  html[data-theme="dark"] h3,
  html[data-theme="dark"] h4,
  html[data-theme="dark"] h5,
  html[data-theme="dark"] h6 { color: #f8fafc; }
  html[data-theme="dark"] hr { border-top-color: rgba(255, 255, 255, 0.12); }
  html[data-theme="dark"] figcaption { color: #9ca6b8; }
  html[data-theme="dark"] pre {
    border-color: rgba(255, 255, 255, 0.12);
    background: #242933;
  }
  html[data-theme="dark"] :not(pre) > code { background: #242933; }
  html[data-theme="dark"] a { color: #e5e5e5; }
  html[data-theme="dark"] blockquote {
    border-left-color: rgba(96, 165, 250, 0.5);
    color: #9ca6b8;
  }
  html[data-theme="dark"] th,
  html[data-theme="dark"] td { border-color: rgba(255, 255, 255, 0.12); }
  html[data-theme="dark"] th { background: #242933; }
`

function detailGestureBridgeScript(bridge: DetailGestureBridgeOptions) {
  return `<script>
(() => {
  let startX = 0;
  let startY = 0;
  let tracking = false;
  let intent = null;
  let metricsTicking = false;
  let resizeObserver = null;
  const frameId = '${bridge.frameId}';
  const preferTouchEvents = 'ontouchstart' in window || navigator.maxTouchPoints > 0;
  const post = (phase, touch) => {
    window.parent.postMessage({
      type: 'messagefeed-detail-gesture',
      frameId,
      phase,
      startX,
      startY,
      x: touch.clientX,
      y: touch.clientY,
      dx: touch.clientX - startX,
      dy: touch.clientY - startY,
      t: touch.timeStamp,
      source: 'detail-frame'
    }, '*');
  };
  const scrollMetrics = () => {
    const doc = document.documentElement;
    const body = document.body;
    const content = document.getElementById('messagefeed-detail-body');
    const contentRect = content?.getBoundingClientRect();
    const scrollHeight = Math.max(
      doc.scrollHeight || 0,
      body.scrollHeight || 0,
      content?.scrollHeight || 0,
      contentRect ? Math.ceil(contentRect.height) : 0
    );
    const clientHeight = window.innerHeight || doc.clientHeight || body.clientHeight || 0;
    return {
      scrollTop: 0,
      scrollHeight,
      clientHeight
    };
  };
  const postScrollMetrics = () => {
    window.parent.postMessage({
      type: 'messagefeed-detail-scroll',
      frameId,
      ...scrollMetrics()
    }, '*');
  };
  const requestScrollMetrics = () => {
    if (metricsTicking) return;
    metricsTicking = true;
    requestAnimationFrame(() => {
      metricsTicking = false;
      postScrollMetrics();
    });
  };
  window.addEventListener('resize', () => requestAnimationFrame(postScrollMetrics), { passive: true });
  window.addEventListener('message', (event) => {
    if (event.data?.type !== 'messagefeed-detail-scroll-to') return;
    if (event.data?.frameId && event.data.frameId !== frameId) return;
    requestAnimationFrame(postScrollMetrics);
  });
  window.addEventListener('load', () => {
    requestAnimationFrame(() => {
      postScrollMetrics();
      if ('ResizeObserver' in window) {
        resizeObserver = new ResizeObserver(() => requestAnimationFrame(postScrollMetrics));
        const content = document.getElementById('messagefeed-detail-body');
        resizeObserver.observe(document.documentElement);
        resizeObserver.observe(document.body);
        if (content) resizeObserver.observe(content);
      }
      window.setTimeout(postScrollMetrics, ${bridge.metricsInitialDelay});
      window.setTimeout(postScrollMetrics, ${bridge.metricsSettledDelay});
    });
  });
  window.addEventListener('touchstart', (event) => {
    if (!preferTouchEvents) return;
    if (event.touches.length !== 1) return;
    startX = event.touches[0].clientX;
    startY = event.touches[0].clientY;
    tracking = true;
    intent = null;
    post('start', event.touches[0]);
  }, { passive: true, capture: true });
  window.addEventListener('touchmove', (event) => {
    if (!preferTouchEvents) return;
    if (!tracking || event.touches.length !== 1) return;
    const touch = event.touches[0];
    const dx = touch.clientX - startX;
    const dy = touch.clientY - startY;
    const absX = Math.abs(dx);
    const absY = Math.abs(dy);
    if (!intent) {
      if (absX > 3 && absX > absY * 0.52) {
        intent = 'horizontal';
      } else {
        post('move', touch);
        requestScrollMetrics();
        return;
      }
    }
    if (event.cancelable) {
      event.preventDefault();
    }
    post('move', touch);
  }, { passive: false, capture: true });
  window.addEventListener('touchcancel', (event) => {
    if (!preferTouchEvents) return;
    const touch = event.changedTouches[0];
    if (tracking && touch) post('cancel', touch);
    requestScrollMetrics();
    tracking = false;
    intent = null;
  }, { passive: true, capture: true });
  window.addEventListener('touchend', (event) => {
    if (!preferTouchEvents) return;
    const touch = event.changedTouches[0];
    if (!touch) return;
    if (tracking) post('end', touch);
    requestScrollMetrics();
    tracking = false;
    intent = null;
  }, { passive: true, capture: true });
  if (!preferTouchEvents && window.PointerEvent) {
    let pointerTracking = false;
    let pointerIntent = null;
    let pointerId = null;
    window.addEventListener('pointerdown', (event) => {
      if (event.pointerType !== 'touch' || !event.isPrimary) return;
      pointerId = event.pointerId;
      startX = event.clientX;
      startY = event.clientY;
      pointerTracking = true;
      pointerIntent = null;
      post('start', event);
    }, { passive: true, capture: true });
    window.addEventListener('pointermove', (event) => {
      if (!pointerTracking || event.pointerId !== pointerId || event.pointerType !== 'touch') return;
      const dx = event.clientX - startX;
      const dy = event.clientY - startY;
      const absX = Math.abs(dx);
      const absY = Math.abs(dy);
      if (!pointerIntent) {
        if (absX > 3 && absX > absY * 0.52) {
          pointerIntent = 'horizontal';
        } else {
          post('move', event);
          requestScrollMetrics();
          return;
        }
      }
      if (event.cancelable) {
        event.preventDefault();
      }
      post('move', event);
    }, { passive: false, capture: true });
    window.addEventListener('pointercancel', (event) => {
      if (pointerTracking && event.pointerId === pointerId) post('cancel', event);
      requestScrollMetrics();
      pointerTracking = false;
      pointerIntent = null;
      pointerId = null;
    }, { passive: true, capture: true });
    window.addEventListener('pointerup', (event) => {
      if (pointerTracking && event.pointerId === pointerId) post('end', event);
      requestScrollMetrics();
      pointerTracking = false;
      pointerIntent = null;
      pointerId = null;
    }, { passive: true, capture: true });
  }
})();
<\/script>`
}

export function buildDetailDocument(options: DetailDocumentOptions) {
  const theme = options.dark ? 'dark' : 'light'
  const bridge = options.gestureBridge ? detailGestureBridgeScript(options.gestureBridge) : ''
  return `<!doctype html>
<html data-theme="${theme}">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width, initial-scale=1" />
<base target="_blank" />
<style>
  :root { color-scheme: ${theme}; }
${detailDocumentStyle}
</style>
</head>
<body>
<main id="messagefeed-detail-body">
${options.body}
</main>
${bridge}
</body>
</html>`
}

export function formatItemDate(item?: Pick<FeedItem, 'published_at' | 'fetched_at'> | null) {
  const published = Date.parse(item?.published_at ?? '')
  const hasPublication = Number.isFinite(published)
  const timestamp = hasPublication ? published : Date.parse(item?.fetched_at ?? '')
  if (!Number.isFinite(timestamp)) return { text: '时间未知' }

  const date = new Date(timestamp)
  const formatted = readerDateFormatter.format(date)
  return { datetime: date.toISOString(), text: `${hasPublication ? '发布于' : '拉取于'} ${formatted}` }
}
