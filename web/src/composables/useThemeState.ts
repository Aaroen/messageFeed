import { readonly, ref } from 'vue'

const themeStorageKey = 'messagefeed-theme'
const dark = ref(false)
let systemMediaQuery: MediaQueryList | null = null
let systemThemeListenerBound = false

function readStoredTheme(): 'dark' | 'light' | null {
  if (typeof localStorage === 'undefined') {
    return null
  }
  try {
    const stored = localStorage.getItem(themeStorageKey)
    if (stored === 'dark' || stored === 'light') {
      return stored
    }
  } catch {
    return null
  }
  return null
}

function prefersSystemDark(): boolean {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
    return false
  }
  return window.matchMedia('(prefers-color-scheme: dark)').matches
}

function applyTheme(nextDark: boolean) {
  if (typeof document === 'undefined') {
    return
  }
  document.querySelector('meta[name=theme-color]')?.setAttribute('content', nextDark ? '#000000' : '#f5f6f8')
  if (nextDark) {
    document.documentElement.setAttribute('data-theme', 'dark')
    document.body?.setAttribute('data-theme', 'dark')
    return
  }
  document.documentElement.removeAttribute('data-theme')
  document.body?.removeAttribute('data-theme')
}

function saveTheme(nextDark: boolean) {
  if (typeof localStorage === 'undefined') {
    return
  }
  try {
    localStorage.setItem(themeStorageKey, nextDark ? 'dark' : 'light')
  } catch {
    // ignore storage quota / privacy mode errors
  }
}

function bindSystemThemeListener() {
  if (systemThemeListenerBound || typeof window === 'undefined' || typeof window.matchMedia !== 'function') {
    return
  }
  systemMediaQuery = window.matchMedia('(prefers-color-scheme: dark)')
  const handleChange = (event: MediaQueryListEvent) => {
    if (readStoredTheme() !== null) {
      return
    }
    dark.value = event.matches
    applyTheme(event.matches)
  }
  if (typeof systemMediaQuery.addEventListener === 'function') {
    systemMediaQuery.addEventListener('change', handleChange)
  } else if (typeof systemMediaQuery.addListener === 'function') {
    systemMediaQuery.addListener(handleChange)
  }
  systemThemeListenerBound = true
}

export function useThemeState() {
  function setDark(nextDark: boolean, options: { persist?: boolean } = {}) {
    dark.value = nextDark
    applyTheme(nextDark)
    if (options.persist ?? true) {
      saveTheme(nextDark)
    }
  }

  function load() {
    const stored = readStoredTheme()
    const nextDark = stored === 'dark' ? true : stored === 'light' ? false : prefersSystemDark()
    setDark(nextDark, { persist: false })
    bindSystemThemeListener()
  }

  function toggle() {
    setDark(!dark.value)
  }

  return {
    dark: readonly(dark),
    load,
    setDark,
    toggle,
  }
}
