import { expectAccessible, open, resourceId, test } from './fixtures'

/** Every screen, as a deep link, with the title it should show. */
const SCREENS: { path: string; title: string | RegExp }[] = [
  { path: '/', title: 'Overview' },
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

for (const screen of SCREENS) {
  test(`${screen.path} loads and meets WCAG AA`, async ({ page }) => {
    await open(page, screen.path, screen.title)
    await expectAccessible(page)
  })
}

for (const tab of ['middlewares', 'service', 'router', 'security']) {
  test(`the resource ${tab} tab loads and meets WCAG AA`, async ({ page }) => {
    const id = await resourceId(page, 'app.example.com')
    await open(page, `/resources/${id}/${tab}`, 'app.example.com')
    await expectAccessible(page)
  })
}
