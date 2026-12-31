import { mkdirSync } from 'node:fs'
import { join } from 'node:path'

import type { Page } from '@playwright/test'

import { expect, open, resourceId, test } from './fixtures'

/**
 * Saves a picture of every screen at a desktop and a phone width, in the
 * theme the project runs in, so a layout change can be looked over before
 * and after. The pictures go to test-results/screenshots, which CI keeps as
 * an artifact. Nothing here checks the pictures; the other specs check the
 * screens.
 */
const WIDTHS = [
  { name: 'desktop', width: 1440, height: 900 },
  { name: 'phone', width: 390, height: 844 },
] as const

interface Shot {
  name: string
  path: (page: Page) => Promise<string>
  title: string | RegExp
}

const fixed = (path: string) => async () => path
const resource = (host: string, tab: string) => async (page: Page) => `/resources/${await resourceId(page, host)}/${tab}`

const SHOTS: Shot[] = [
  { name: '01-dashboard', path: fixed('/'), title: 'Dashboard' },
  { name: '02-resources', path: fixed('/resources'), title: 'Resources' },
  { name: '03-resource-middlewares', path: resource('app.example.com', 'middlewares'), title: 'app.example.com' },
  { name: '04-resource-service', path: resource('app.example.com', 'service'), title: 'app.example.com' },
  { name: '05-resource-router', path: resource('app.example.com', 'router'), title: 'app.example.com' },
  { name: '06-resource-security', path: resource('app.example.com', 'security'), title: 'app.example.com' },
  { name: '07-gateway-middlewares', path: resource('ssh.example.com', 'middlewares'), title: 'ssh.example.com' },
  { name: '08-middlewares', path: fixed('/middlewares'), title: 'Middlewares' },
  { name: '09-middleware-new', path: fixed('/middlewares/new'), title: 'New middleware' },
  { name: '10-services', path: fixed('/services'), title: 'Services' },
  { name: '11-service-new', path: fixed('/services/new'), title: 'New service' },
  { name: '12-plugins-installed', path: fixed('/plugins/installed'), title: 'Plugins' },
  { name: '13-plugins-catalogue', path: fixed('/plugins/catalogue'), title: 'Plugins' },
  { name: '14-security-tls', path: fixed('/security/tls'), title: 'Security' },
  { name: '15-security-headers', path: fixed('/security/headers'), title: 'Security' },
  { name: '16-security-mtls', path: fixed('/security/mtls'), title: 'Security' },
  { name: '17-traefik-routers', path: fixed('/traefik/routers'), title: 'Traefik' },
  { name: '18-settings', path: fixed('/settings'), title: 'Settings' },
]

for (const shot of SHOTS) {
  test(`saves pictures of ${shot.name} at desktop and phone widths`, async ({ page }, info) => {
    const folder = join('test-results', 'screenshots', info.project.name)
    mkdirSync(folder, { recursive: true })
    for (const size of WIDTHS) {
      await page.setViewportSize({ width: size.width, height: size.height })
      await open(page, await shot.path(page), shot.title)
      // Every loading placeholder gives way to its data before the picture.
      await expect(page.locator('output[aria-label^="Loading"]')).toHaveCount(0)
      await page.screenshot({ path: join(folder, `${shot.name}-${size.name}.png`), fullPage: true })
    }
  })
}
