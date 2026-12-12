export type Theme = 'light' | 'dark'

/** The key public/theme-init.js reads before the first paint. Keep the two in step. */
export const THEME_KEY = 'mm-theme'

/** The saved choice when there is one, otherwise the system preference. */
export function startingTheme(saved: string | null, systemDark: boolean): Theme {
  if (saved === 'light' || saved === 'dark') return saved
  return systemDark ? 'dark' : 'light'
}

export function otherTheme(theme: Theme): Theme {
  return theme === 'dark' ? 'light' : 'dark'
}
