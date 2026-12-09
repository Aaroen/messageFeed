const HTML_ESCAPE_MAP: Record<string, string> = {
  '&': '&amp;',
  '<': '&lt;',
  '>': '&gt;',
  '"': '&quot;',
  "'": '&#39;',
}

export function escapeHTML(value: string): string {
  return value.replace(/[&<>"']/g, (char) => HTML_ESCAPE_MAP[char] || char)
}

const LANGUAGE_ALIASES: Record<string, string> = {
  javascript: 'js',
  js: 'js',
  mjs: 'js',
  cjs: 'js',
  typescript: 'ts',
  ts: 'ts',
  jsx: 'js',
  tsx: 'ts',
  vue: 'html',
  golang: 'go',
  go: 'go',
  python: 'py',
  py: 'py',
  bash: 'bash',
  sh: 'bash',
  zsh: 'bash',
  shell: 'bash',
  json: 'json',
  jsonc: 'json',
  yaml: 'yaml',
  yml: 'yaml',
  sql: 'sql',
  html: 'html',
  xml: 'html',
  svg: 'html',
  css: 'css',
  scss: 'css',
}

export function normalizeCodeLanguage(lang?: string): string {
  const token = (lang || '').trim().toLowerCase().split(/\s+/)[0] || ''
  return LANGUAGE_ALIASES[token] || token
}

const KEYWORD_SETS: Record<string, Set<string>> = {
  js: new Set(['async', 'await', 'break', 'case', 'catch', 'class', 'const', 'continue', 'default', 'delete', 'else', 'export', 'extends', 'finally', 'for', 'from', 'function', 'if', 'import', 'in', 'instanceof', 'let', 'new', 'of', 'return', 'static', 'switch', 'throw', 'try', 'typeof', 'var', 'void', 'while', 'yield']),
  ts: new Set(['abstract', 'as', 'async', 'await', 'break', 'case', 'catch', 'class', 'const', 'continue', 'default', 'delete', 'else', 'enum', 'export', 'extends', 'finally', 'for', 'from', 'function', 'if', 'implements', 'import', 'in', 'instanceof', 'interface', 'keyof', 'let', 'namespace', 'new', 'of', 'private', 'protected', 'public', 'readonly', 'return', 'static', 'switch', 'throw', 'try', 'type', 'typeof', 'var', 'void', 'while', 'yield']),
  go: new Set(['break', 'case', 'chan', 'const', 'continue', 'default', 'defer', 'else', 'fallthrough', 'for', 'func', 'go', 'goto', 'if', 'import', 'interface', 'map', 'package', 'range', 'return', 'select', 'struct', 'switch', 'type', 'var']),
  py: new Set(['and', 'as', 'assert', 'async', 'await', 'break', 'class', 'continue', 'def', 'del', 'elif', 'else', 'except', 'finally', 'for', 'from', 'global', 'if', 'import', 'in', 'is', 'lambda', 'nonlocal', 'not', 'or', 'pass', 'raise', 'return', 'try', 'while', 'with', 'yield']),
  bash: new Set(['case', 'do', 'done', 'elif', 'else', 'esac', 'export', 'fi', 'for', 'function', 'if', 'in', 'local', 'readonly', 'return', 'then', 'unset', 'until', 'while']),
  sql: new Set(['alter', 'and', 'as', 'asc', 'between', 'by', 'case', 'create', 'delete', 'desc', 'distinct', 'drop', 'else', 'end', 'exists', 'from', 'group', 'having', 'in', 'index', 'inner', 'insert', 'into', 'is', 'join', 'left', 'like', 'limit', 'not', 'null', 'offset', 'on', 'or', 'order', 'outer', 'primary', 'right', 'select', 'set', 'table', 'then', 'union', 'update', 'values', 'when', 'where', 'with']),
}

const LITERALS = new Set(['true', 'false', 'null', 'undefined', 'nil', 'None', 'True', 'False'])

function wrapToken(cls: string, text: string): string {
  return `<span class="hl-${cls}">${escapeHTML(text)}</span>`
}

function highlightCodeLine(code: string, lang: string): string {
  if (lang === 'json') {
    const tokenPattern = /"(?:\\.|[^"\\])*"(?=\s*:)|"(?:\\.|[^"\\])*"|\b(?:true|false|null)\b|-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?/g
    let out = ''
    let last = 0
    for (const match of code.matchAll(tokenPattern)) {
      const index = match.index ?? 0
      const value = match[0]
      out += escapeHTML(code.slice(last, index))
      if (value.startsWith('"')) {
        const after = code.slice(index + value.length)
        out += wrapToken(/^\s*:/.test(after) ? 'attr' : 'string', value)
      } else if (value === 'true' || value === 'false' || value === 'null') {
        out += wrapToken('literal', value)
      } else {
        out += wrapToken('number', value)
      }
      last = index + value.length
    }
    return out + escapeHTML(code.slice(last))
  }

  if (lang === 'html') {
    const tokenPattern = /<!--[\s\S]*?-->|<\/?[a-zA-Z0-9:-]+(?:\s+[^>]*?)?\/?>/g
    let out = ''
    let last = 0
    for (const match of code.matchAll(tokenPattern)) {
      const index = match.index ?? 0
      const value = match[0]
      out += escapeHTML(code.slice(last, index))
      if (value.startsWith('<!--')) {
        out += wrapToken('comment', value)
      } else {
        out += value.replace(
          /(<\/?)([a-zA-Z0-9:-]+)|([:@a-zA-Z0-9_-]+)(=)("[^"]*"|'[^']*')/g,
          (_, bracket, tag, attr, eq, str) => {
            if (tag) return `${escapeHTML(bracket)}${wrapToken('tag', tag)}`
            return `${wrapToken('attr', attr)}${escapeHTML(eq)}${wrapToken('string', str)}`
          },
        )
      }
      last = index + value.length
    }
    return out + escapeHTML(code.slice(last))
  }

  if (lang === 'yaml') {
    const tokenPattern = /#[^\n]*|"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|^[ \t-]*[a-zA-Z0-9_.-]+(?=\s*:)|\b(?:true|false|null)\b|\b\d+(?:\.\d+)?\b/gm
    let out = ''
    let last = 0
    for (const match of code.matchAll(tokenPattern)) {
      const index = match.index ?? 0
      const value = match[0]
      out += escapeHTML(code.slice(last, index))
      if (value.startsWith('#')) out += wrapToken('comment', value)
      else if (value.startsWith('"') || value.startsWith("'")) out += wrapToken('string', value)
      else if (LITERALS.has(value)) out += wrapToken('literal', value)
      else if (/^\d/.test(value)) out += wrapToken('number', value)
      else {
        const leading = value.match(/^[ \t-]*/)?.[0] || ''
        out += `${escapeHTML(leading)}${wrapToken('attr', value.slice(leading.length))}`
      }
      last = index + value.length
    }
    return out + escapeHTML(code.slice(last))
  }

  const keywords = KEYWORD_SETS[lang]
  if (!keywords && lang !== 'css') {
    return escapeHTML(code)
  }

  const tokenPattern = lang === 'py' || lang === 'bash'
    ? /#[^\n]*|"""[\s\S]*?"""|'''[\s\S]*?'''|"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|\$[a-zA-Z_][a-zA-Z0-9_]*|\b\d+(?:\.\d+)?\b|\b[A-Za-z_][A-Za-z0-9_]*\b/g
    : lang === 'sql'
      ? /--[^\n]*|\/\*[\s\S]*?\*\/|'(?:''|[^'])*'|\b\d+(?:\.\d+)?\b|\b[A-Za-z_][A-Za-z0-9_]*\b/g
      : lang === 'css'
        ? /\/\*[\s\S]*?\*\/|"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|#[0-9a-fA-F]{3,8}\b|--[a-zA-Z0-9_-]+|\b\d+(?:\.\d+)?(?:px|rem|em|%|vh|vw|dvh|ms|s|deg)?\b|@[a-zA-Z-]+|[a-zA-Z-]+(?=\s*:)/g
        : /\/\/[^\n]*|\/\*[\s\S]*?\*\/|`(?:\\.|[^`\\])*`|"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|\b0x[0-9a-fA-F]+\b|\b\d+(?:\.\d+)?\b|\b[A-Za-z_][A-Za-z0-9_]*\b/g

  let out = ''
  let last = 0
  for (const match of code.matchAll(tokenPattern)) {
    const index = match.index ?? 0
    const value = match[0]
    out += escapeHTML(code.slice(last, index))
    if (value.startsWith('//') || value.startsWith('/*') || value.startsWith('--') || ((lang === 'py' || lang === 'bash') && value.startsWith('#'))) {
      out += wrapToken('comment', value)
    } else if (value.startsWith('"') || value.startsWith("'") || value.startsWith('`')) {
      out += wrapToken('string', value)
    } else if (lang === 'css') {
      if (value.startsWith('--') || value.startsWith('@')) out += wrapToken('keyword', value)
      else if (value.startsWith('#') || /^\d/.test(value)) out += wrapToken('number', value)
      else out += wrapToken('attr', value)
    } else if (lang === 'bash' && value.startsWith('$')) {
      out += wrapToken('attr', value)
    } else if (/^\d/.test(value)) {
      out += wrapToken('number', value)
    } else if (LITERALS.has(value)) {
      out += wrapToken('literal', value)
    } else {
      const normalized = lang === 'sql' ? value.toLowerCase() : value
      if (keywords?.has(normalized)) {
        out += wrapToken('keyword', value)
      } else {
        out += escapeHTML(value)
      }
    }
    last = index + value.length
  }
  return out + escapeHTML(code.slice(last))
}

export function highlightCode(code: string, lang?: string): string {
  const normalized = normalizeCodeLanguage(lang)
  return highlightCodeLine(code, normalized)
}
