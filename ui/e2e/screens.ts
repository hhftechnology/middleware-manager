/** Every screen, as a deep link, with the title it should show. */
export const SCREENS: { path: string; title: string | RegExp }[] = [
  { path: '/', title: 'Dashboard' },
  { path: '/resources', title: 'Resources' },
  { path: '/middlewares', title: 'Middlewares' },
  { path: '/middlewares/new', title: 'New middleware' },
  { path: '/services', title: 'Services' },
  { path: '/services/new', title: 'New service' },
  { path: '/plugins/installed', title: 'Plugins' },
  { path: '/plugins/catalogue', title: 'Plugins' },
  { path: '/security/tls', title: 'Security' },
  { path: '/security/headers', title: 'Security' },
  { path: '/security/mtls', title: 'Security' },
  { path: '/traefik/routers', title: 'Traefik' },
  { path: '/traefik/services', title: 'Traefik' },
  { path: '/traefik/middlewares', title: 'Traefik' },
  { path: '/traefik/entrypoints', title: 'Traefik' },
  { path: '/settings', title: 'Settings' },
  { path: '/no-such-page', title: 'Page not found' },
]

/** The tabs of one resource, each a screen of its own. */
export const RESOURCE_TABS = ['middlewares', 'service', 'router', 'security']
