import { useEffect, useState } from 'react'

import { startingTheme, THEME_KEY, type Theme } from '@/lib/theme'

function savedTheme(): string | null {
  try {
    return localStorage.getItem(THEME_KEY)
  } catch {
    return null
  }
}

/**
 * The document's light or dark switch. The design system's controls report
 * the choice and never touch the document, so the app writes `.dark` on
 * `<html>`, where the semantic tokens look for it, and remembers the choice.
 */
export function useDocumentTheme(): [Theme, (theme: Theme) => void] {
  const [theme, setTheme] = useState<Theme>(() =>
    startingTheme(savedTheme(), window.matchMedia('(prefers-color-scheme: dark)').matches),
  )

  useEffect(() => {
    document.documentElement.classList.toggle('dark', theme === 'dark')
    try {
      localStorage.setItem(THEME_KEY, theme)
    } catch {
      // Storage can be refused in a private window; the page still switches.
    }
  }, [theme])

  return [theme, setTheme]
}
