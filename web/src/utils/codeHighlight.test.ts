import { describe, expect, it } from 'vitest'
import { highlightCode, normalizeCodeLanguage } from './codeHighlight'

describe('codeHighlight', () => {
  it('normalizes common language aliases', () => {
    expect(normalizeCodeLanguage('typescript')).toBe('ts')
    expect(normalizeCodeLanguage('golang')).toBe('go')
    expect(normalizeCodeLanguage('shell')).toBe('bash')
    expect(normalizeCodeLanguage('yml')).toBe('yaml')
  })

  it('escapes html safely in highlighted and plain code blocks', () => {
    const out = highlightCode('<script>alert(1)</script>', 'txt')
    expect(out).toBe('&lt;script&gt;alert(1)&lt;/script&gt;')
    const tsOut = highlightCode('const x = "<img onerror=alert(1)>"', 'ts')
    expect(tsOut).toContain('<span class="hl-keyword">const</span>')
    expect(tsOut).toContain('&lt;img onerror=alert(1)&gt;')
    expect(tsOut).not.toContain('<img')
  })

  it('highlights json keys, strings, numbers, and literals', () => {
    const out = highlightCode('{"ok": true, "count": 42, "name": "feed"}', 'json')
    expect(out).toContain('<span class="hl-attr">&quot;ok&quot;</span>')
    expect(out).toContain('<span class="hl-literal">true</span>')
    expect(out).toContain('<span class="hl-number">42</span>')
    expect(out).toContain('<span class="hl-string">&quot;feed&quot;</span>')
  })
})
