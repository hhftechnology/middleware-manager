import {
  Activity,
  Globe,
  Layers,
  LayoutDashboard,
  Puzzle,
  Server,
  Settings,
  ShieldCheck,
  type LucideIcon,
} from 'lucide-react'

export interface NavRoute {
  path: string
  label: string
  icon: LucideIcon
}

/** The rail, in order. Every entry is a screen with its own address. */
export const NAV_ROUTES: readonly NavRoute[] = [
  { path: '/', label: 'Dashboard', icon: LayoutDashboard },
  { path: '/resources', label: 'Resources', icon: Globe },
  { path: '/middlewares', label: 'Middlewares', icon: Layers },
  { path: '/services', label: 'Services', icon: Server },
  { path: '/plugins', label: 'Plugins', icon: Puzzle },
  { path: '/security', label: 'Security', icon: ShieldCheck },
  { path: '/traefik', label: 'Traefik', icon: Activity },
  { path: '/settings', label: 'Settings', icon: Settings },
]

/** Whether a rail entry is the current page: Dashboard only at the root, the others for their whole subtree. */
export function isCurrent(routePath: string, pathname: string): boolean {
  if (routePath === '/') return pathname === '/'
  return pathname === routePath || pathname.startsWith(`${routePath}/`)
}

/** A resource's screen, opened on one of its tabs. */
export function resourcePath(id: string, tab = 'middlewares'): string {
  return `/resources/${encodeURIComponent(id)}/${tab}`
}

/** A middleware's edit screen. */
export function middlewarePath(id: string): string {
  return `/middlewares/${encodeURIComponent(id)}`
}

/** A service's edit screen. */
export function servicePath(id: string): string {
  return `/services/${encodeURIComponent(id)}`
}
