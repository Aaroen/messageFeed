import { readonly, ref } from 'vue'

const themeStorageKey = 'messagefeed-theme'
const dark = ref(false)

function applyTheme(nextDark: boolean) {
  if (typeof document === 'undefined') {
    return
  }
  document.querySelector('meta[name=theme-color]')?.setAttribute('content', nextDark ? '#000000' : '#f5f6f8')
  if (nextDark) {
    document.documentElement.setAttribute('data-theme', 'dark')
    document.body.setAttribute('data-theme', 'dark')
    return
  }
  document.documentElement.removeAttribute('data-theme')
  document.body.removeAttribute('data-theme')
}

function saveTheme(nextDark: boolean) {
  if (typeof localStorage === 'undefined') {
    return
  }
  localStorage.setItem(themeStorageKey, nextDark ? 'dark' : 'light')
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
    let storedDark = false
    if (typeof localStorage !== 'undefined') {
      const stored = localStorage.getItem(themeStorageKey)
      if (stored === 'dark') {
        storedDark = true
      } else if (stored === null && typeof window !== 'undefined' && typeof window.matchMedia === 'function') {
        storedDark = window.matchMedia('(prefers-color-scheme: dark)').matches
      }
    }
    setDark(storedDark, { persist: false })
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
