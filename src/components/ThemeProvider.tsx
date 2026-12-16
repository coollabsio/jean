import { useCallback, useLayoutEffect, useMemo, useState, useRef } from 'react'
import { ThemeProviderContext, type Theme } from '@/lib/theme-context'
import { applyThemeColours } from '@/lib/custom-themes'
import { applyContrastFixes } from '@/lib/theme-contrast'
import { syncMobileTheme } from '@/lib/mobile-theme'
import { useClientPreferences } from '@/hooks/useClientPreferences'
import { usePreferences } from '@/services/preferences'

interface ThemeProviderProps {
  children: React.ReactNode
  defaultTheme?: Theme
  storageKey?: string
}

export function ThemeProvider({
  children,
  defaultTheme = 'dark',
  storageKey = 'ui-theme',
  ...props
}: ThemeProviderProps) {
  const [theme, setTheme] = useState<Theme>(
    () => (localStorage.getItem(storageKey) as Theme) || defaultTheme
  )

  // Load theme from persistent preferences
  const { data: preferences } = usePreferences()
  const hasSyncedPreferences = useRef(false)

  // Sync theme with preferences when they load
  // This is a legitimate case of syncing with external async state (persistent preferences)
  // The ref ensures this only happens once when preferences first load
  useLayoutEffect(() => {
    if (preferences?.theme && !hasSyncedPreferences.current) {
      hasSyncedPreferences.current = true
      // eslint-disable-next-line react-hooks/set-state-in-effect -- Syncing with external async preferences on initial load
      setTheme(preferences.theme as Theme)
    }
  }, [preferences?.theme])

  const { preferences: clientPreferences } = useClientPreferences()
  const customTheme = clientPreferences.custom_themes.find(
    custom => custom.id === clientPreferences.custom_theme
  )

  // Layout effect so imported theme colours land before the first paint and
  // the built-in palette doesn't flash on startup.
  useLayoutEffect(() => {
    const root = window.document.documentElement

    const applyTheme = (resolvedTheme: 'light' | 'dark') => {
      root.classList.remove('light', 'dark')
      root.classList.add(resolvedTheme)
      const colours = customTheme?.[resolvedTheme]
      applyThemeColours(root.style, colours)
      // Imported themes often pair text and surface colours that fail WCAG.
      if (colours) applyContrastFixes(root)
      syncMobileTheme(root, resolvedTheme === 'dark')
    }

    if (theme === 'system') {
      const mql = window.matchMedia('(prefers-color-scheme: dark)')
      applyTheme(mql.matches ? 'dark' : 'light')

      const handler = (e: MediaQueryListEvent) => {
        applyTheme(e.matches ? 'dark' : 'light')
      }
      mql.addEventListener('change', handler)
      return () => mql.removeEventListener('change', handler)
    }

    applyTheme(theme)
  }, [theme, customTheme])

  const stableSetTheme = useCallback(
    (newTheme: Theme) => {
      localStorage.setItem(storageKey, newTheme)
      setTheme(newTheme)
    },
    [storageKey]
  )

  const value = useMemo(
    () => ({
      theme,
      setTheme: stableSetTheme,
    }),
    [theme, stableSetTheme]
  )

  return (
    <ThemeProviderContext.Provider {...props} value={value}>
      {children}
    </ThemeProviderContext.Provider>
  )
}
