import type { ReactNode } from 'react'
import { Moon, Sun } from 'lucide-react'
import { Link as RouterLink, Outlet, useLocation } from 'react-router'

import { AppShell } from '@/design-system/components/AppShell'
import { MobileNav, NavItem, SideNav } from '@/design-system/components/Nav'
import { Toast } from '@/design-system/components/Toast'
import { otherTheme } from '@/lib/theme'

import { HomeLogo } from './HomeLogo'
import { isCurrent, NAV_ROUTES } from './routes'
import { useDocumentTheme } from './useDocumentTheme'

/**
 * The frame every screen sits in: the rail beside a bordered page, and the
 * phone bar in its place on a small screen. Each screen brings its own top
 * bar and content into the page.
 */
export function Shell() {
  const { pathname } = useLocation()
  const [theme, setTheme] = useDocumentTheme()

  const sections = (
    <SideNav.Section>
      {NAV_ROUTES.map((route) => (
        <NavItem
          key={route.path}
          href={route.path}
          render={<RouterLink to={route.path} />}
          startIcon={route.icon}
          selected={isCurrent(route.path, pathname)}
        >
          {route.label}
        </NavItem>
      ))}
    </SideNav.Section>
  )

  const themeItem = (iconOnly: boolean): ReactNode => {
    const label = theme === 'dark' ? 'Light mode' : 'Dark mode'
    const icon = theme === 'dark' ? Sun : Moon
    const toggle = () => setTheme(otherTheme(theme))
    return iconOnly ? (
      <NavItem startIcon={icon} aria-label={label} onClick={toggle} />
    ) : (
      <NavItem startIcon={icon} onClick={toggle}>
        {label}
      </NavItem>
    )
  }

  return (
    <>
      <AppShell mode="contained">
        <SideNav aria-label="Main" logo={<HomeLogo />} utilities={themeItem(false)}>
          {sections}
        </SideNav>
        <AppShell.Page className="@container/page">
          <Outlet />
        </AppShell.Page>
        <MobileNav aria-label="Main" logo={<HomeLogo />} utilities={themeItem(true)}>
          {sections}
        </MobileNav>
      </AppShell>
      <Toast.Viewport />
    </>
  )
}
