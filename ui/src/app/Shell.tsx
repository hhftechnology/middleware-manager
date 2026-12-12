import { useState, type ReactNode } from 'react'
import { ArrowUpRight, Moon, Sun } from 'lucide-react'
import { Link as RouterLink, Outlet, useLocation } from 'react-router'

import { AppShell } from '@/design-system/components/AppShell'
import { Icon } from '@/design-system/components/Icon'
import { MobileNav, NavItem, SideNav } from '@/design-system/components/Nav'
import { Toast } from '@/design-system/components/Toast'
import { PROJECT_LINKS } from '@/lib/project'
import { otherTheme } from '@/lib/theme'

import { BrandName, HomeLogo } from './HomeLogo'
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
  const [collapsed, setCollapsed] = useState(false)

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

  // A link that leaves the app says so the way the design system's Link does:
  // an arrow, and "(opens in new tab)" in its name.
  const project = (
    <SideNav.Section header="Project">
      {PROJECT_LINKS.map((link) => (
        <NavItem
          key={link.href}
          size="small"
          href={link.href}
          render={(props) => (
            <a {...props} target="_blank" rel="noopener noreferrer">
              {props.children}
            </a>
          )}
          aria-label={`${link.label} (opens in new tab)`}
          startIcon={link.icon}
          end={<Icon icon={ArrowUpRight} size="small" />}
        >
          {link.label}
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
        <SideNav
          aria-label="Main"
          logo={<HomeLogo />}
          collapsed={collapsed}
          onCollapsedChange={setCollapsed}
          top={collapsed ? undefined : <BrandName />}
          bottom={project}
          utilities={themeItem(false)}
        >
          {sections}
        </SideNav>
        <AppShell.Page className="@container/page">
          <Outlet />
        </AppShell.Page>
        <MobileNav aria-label="Main" logo={<HomeLogo />} utilities={themeItem(true)}>
          {sections}
          {project}
        </MobileNav>
      </AppShell>
      <Toast.Viewport />
    </>
  )
}
