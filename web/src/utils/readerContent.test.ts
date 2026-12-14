import { ref } from 'vue'
import { describe, expect, it } from 'vitest'

import { useReaderDetailFrame } from '@/composables/useReaderDetailFrame'
import { formatItemDate, plainPreviewText, sanitizeDetailHTML } from '@/utils/readerContent'

describe('readerContent', () => {
  it('extracts plain preview text from HTML content', () => {
    expect(plainPreviewText('<p>第一段&nbsp;<strong>重点</strong></p>')).toBe('第一段 重点')
  })

  it('sanitizes active HTML content for detail rendering', () => {
    const sanitized = sanitizeDetailHTML(`
      <article onclick="alert(1)" style="color: red">
        <script>alert(1)</script>
        <a href="javascript:alert(1)" data-track-id="1">危险链接</a>
        <img src="https://example.com/a.png" srcset="https://example.com/a2.png 2x" onerror="alert(1)">
        <iframe src="https://example.com"></iframe>
      </article>
    `)

    expect(sanitized).toContain('<article>')
    expect(sanitized).toContain('<a>危险链接</a>')
    expect(sanitized).toContain('<img src="https://example.com/a.png" loading="lazy" decoding="async">')
    expect(sanitized).not.toContain('script')
    expect(sanitized).not.toContain('onclick')
    expect(sanitized).not.toContain('onerror')
    expect(sanitized).not.toContain('javascript:')
    expect(sanitized).not.toContain('srcset')
    expect(sanitized).not.toContain('style=')
    expect(sanitized).not.toContain('iframe')
    expect(sanitized).not.toContain('data-track-id')
  })

  it('converts supported source offsets to Taiwan time, including midnight', () => {
    const item = { published_at: '2026-06-23T17:05:00+01:00', fetched_at: '2026-06-24T06:00:00Z' }
    expect(formatItemDate(item)).toEqual({
      datetime: '2026-06-23T16:05:00.000Z',
      text: expect.stringMatching(/^发布于 06\/24.*00:05$/),
    })
  })

  it('labels the fetch date when the published date is absent or invalid', () => {
    const item = { fetched_at: '2026-06-23T06:00:00Z' }
    const fetched = formatItemDate(item)
    expect(fetched).toEqual({
      datetime: '2026-06-23T06:00:00.000Z',
      text: expect.stringMatching(/^拉取于 06\/23.*14:00$/),
    })
    expect(formatItemDate({ ...item, published_at: 'invalid' })).toEqual(fetched)
    expect(formatItemDate({ fetched_at: 'invalid' })).toEqual({ text: '时间未知' })
  })

  it('syncs reader iframe theme attribute and preserves detail gesture bridge script', () => {
    const darkTheme = ref(false)
    const item = ref({
      id: 42,
      source_id: 7,
      title: '测试文章',
      url: 'https://example.com/post',
      summary: '摘要',
      content_html: '<p>正文内容</p>',
      is_read: false,
      is_favorite: false,
      is_hidden: false,
      fetched_at: '2026-06-23T06:00:00Z',
    })

    const frame = useReaderDetailFrame({
      item,
      darkTheme,
      metricsInitialDelay: 120,
      metricsSettledDelay: 420,
    })

    expect(frame.srcdoc.value).toContain('<html data-theme="light">')
    expect(frame.srcdoc.value).toContain('color-scheme: light;')
    expect(frame.srcdoc.value).toContain("type: 'messagefeed-detail-gesture'")

    darkTheme.value = true

    expect(frame.srcdoc.value).toContain('<html data-theme="dark">')
    expect(frame.srcdoc.value).toContain('color-scheme: dark;')
    expect(frame.srcdoc.value).toContain("type: 'messagefeed-detail-gesture'")
  })

  it('adds lazy loading to images and safe target/rel to external links', () => {
    const html = sanitizeDetailHTML('<p><img src="https://example.com/a.png" alt="pic"><a href="https://example.com/post">link</a><a href="#section">anchor</a></p>')
    expect(html).toContain('loading="lazy"')
    expect(html).toContain('decoding="async"')
    expect(html).toContain('target="_blank"')
    expect(html).toContain('rel="noopener noreferrer"')
    expect(html).toContain('<a href="#section">anchor</a>')
  })

  it('removes template payloads from sanitized detail HTML', () => {
    const html = sanitizeDetailHTML('<template><img src=x onerror=alert(1)></template>')
    expect(html).not.toContain('<template')
    expect(html).not.toContain('onerror')
  })

  it('removes plaintext payloads from sanitized detail HTML', () => {
    const html = sanitizeDetailHTML('<plaintext><img src=x onerror=alert(1)>')
    expect(html).not.toContain('<plaintext')
    expect(html).not.toContain('onerror')
  })

  it('keeps only allowlisted attributes on sanitized detail HTML', () => {
    const html = sanitizeDetailHTML(
      '<p style="color:red" onload="alert(1)" onerror="alert(1)" formaction="javascript:alert(1)" data-track="1" class="x">正文</p>',
    )
    expect(html).toBe('<p>正文</p>')
  })

  it('blocks javascript URLs while preserving safe links and image attributes', () => {
    const html = sanitizeDetailHTML(
      '<a href="javascript:alert(1)">bad</a><a href="vbscript:msgbox(1)">bad2</a><a href="https://example.com/post">good</a><img src="https://example.com/a.png" alt="pic" width="640" height="360">',
    )
    expect(html).not.toContain('javascript:')
    expect(html).not.toContain('vbscript:')
    expect(html).toContain('<a>bad</a>')
    expect(html).toContain('<a>bad2</a>')
    expect(html).toContain('<a href="https://example.com/post" target="_blank" rel="noopener noreferrer">good</a>')
    expect(html).toContain('<img src="https://example.com/a.png" alt="pic" width="640" height="360" loading="lazy" decoding="async">')
  })

  it('removes svg payloads from sanitized detail HTML', () => {
    const html = sanitizeDetailHTML('<svg onload="alert(1)"></svg>')
    expect(html).not.toContain('<svg')
    expect(html).not.toContain('onload')
  })

  it('removes formaction payloads from sanitized detail HTML', () => {
    const html = sanitizeDetailHTML('<button formaction="javascript:alert(1)">go</button>')
    expect(html).not.toContain('<button')
    expect(html).not.toContain('formaction')
    expect(html).not.toContain('javascript:')
  })
})
