import type { Page } from '@playwright/test'

import { confirmed, expect, checkScreen, expectRefusal, open, send, test } from './fixtures'

const REWRITE_BODY = 'github.com/example/rewritebody'
const BADGER = 'github.com/fosrl/badger'

interface InstalledPlugin {
  moduleName: string
  isInstalled: boolean
}

async function staticConfigPath(page: Page) {
  return ((await (await page.request.get('/api/plugins/configpath')).json()) as { path: string }).path
}

let savedPath: string

test.beforeEach(async ({ page }) => {
  savedPath = await staticConfigPath(page)
})

test.afterEach(async ({ page }) => {
  await send(page, 'PUT', '/api/plugins/configpath', { path: savedPath })
  const plugins = (await (await page.request.get('/api/plugins')).json()) as InstalledPlugin[] | null
  for (const plugin of plugins ?? []) {
    if (plugin.isInstalled && plugin.moduleName === REWRITE_BODY) {
      await page.request.delete('/api/plugins/remove', { data: { moduleName: plugin.moduleName } })
    }
  }
})

test('a plugin added to Traefik by hand is listed as a card', async ({ page }) => {
  await open(page, '/plugins/installed', 'Plugins')
  const installed = page.getByRole('list', { name: 'Installed plugins' })
  const badger = installed.getByRole('listitem', { name: 'badger' })
  await expect(badger).toContainText(BADGER)
  await expect(badger).toContainText('v1.8.0')
  await expect(badger).toContainText('In the static configuration')
  // Pangolin's configuration uses it, so it cannot be removed from here.
  await expect(badger).toContainText('Used by 1 middleware')
  await expect(badger.getByText('In use')).toBeVisible()
  // The catalogue knows it, so its card carries the catalogue's summary.
  await expect(badger).toContainText('Middleware auth bouncer for Pangolin.')
  await expect(page.getByText("Traefik's static configuration is not in reach")).toHaveCount(0)
  await checkScreen(page)
})

test('a static configuration at another usual name is found and named', async ({ page }) => {
  await send(page, 'PUT', '/api/plugins/configpath', { path: savedPath.replace(/[^/]+$/, 'traefik-gone.yml') })
  await open(page, '/plugins/installed', 'Plugins')
  await expect(page.getByText(`Reading ${savedPath}`)).toBeVisible()
  await expect(page.getByRole('list', { name: 'Installed plugins' }).getByRole('listitem', { name: 'badger' })).toBeVisible()
  await checkScreen(page)
})

test('a static configuration found beside the path is changed only once confirmed with Use this file', async ({ page }) => {
  await send(page, 'PUT', '/api/plugins/configpath', { path: savedPath.replace(/[^/]+$/, 'traefik-gone.yml') })
  const refused = await page.request.post('/api/plugins/install', { data: { moduleName: REWRITE_BODY, version: 'v1.0.0' } })
  expect(refused.status()).toBe(409)

  await open(page, '/settings', 'Settings')
  await expect(page.getByText(`Reading ${savedPath}`)).toBeVisible()
  await page.getByRole('button', { name: 'Use this file' }).click()
  await confirmed(page, `Using ${savedPath} as Traefik's static configuration`)
  await expect(page.getByRole('button', { name: 'Use this file' })).toHaveCount(0)
  const form = page.getByRole('form', { name: 'Traefik static configuration' })
  await expect(form.getByRole('textbox', { name: 'Static configuration file' })).toHaveValue(savedPath)
  expect(await staticConfigPath(page)).toBe(savedPath)
  await checkScreen(page)
})

test('a plugin is found in the catalogue, installed and removed, with the restart reminder', async ({ page }) => {
  await open(page, '/plugins/catalogue', 'Plugins')
  const catalogue = page.getByRole('list', { name: 'Plugin catalogue' })
  const search = page.getByRole('textbox', { name: 'Search the catalogue' })

  // Most starred first.
  await expect(catalogue.getByRole('listitem').first()).toHaveAccessibleName('Rewrite Body')
  await expect(catalogue.getByRole('listitem', { name: 'Pangolin (Badger)' })).toContainText('Installed')
  await search.fill('country')
  await expect(catalogue.getByRole('listitem')).toHaveCount(1)
  await expect(catalogue).toContainText('Geo Block')
  await search.fill('nothing like this')
  await expect(page.getByText('No plugin matches that search.')).toBeVisible()
  await search.fill('')
  await checkScreen(page)

  await page.getByRole('button', { name: 'Install Rewrite Body' }).click()
  await confirmed(page, `Plugin ${REWRITE_BODY} configured. A Traefik restart is required to load the plugin.`)
  await expect(catalogue.getByRole('listitem', { name: 'Rewrite Body' })).toContainText('Installed')
  await expect(page.getByRole('button', { name: 'Install Rewrite Body' })).toHaveCount(0)

  await page.getByRole('tab', { name: 'Installed' }).click()
  await expect(page).toHaveURL(/\/plugins\/installed$/)
  // Pangolin cannot say which plugins Traefik loaded, so the reminder covers any change.
  await expect(page.getByText('Restart Traefik after a plugin change')).toBeVisible()
  const installed = page.getByRole('list', { name: 'Installed plugins' })
  const card = installed.getByRole('listitem', { name: 'rewritebody' })
  await expect(card).toContainText('In the static configuration')
  await expect(card).toContainText(REWRITE_BODY)
  await checkScreen(page)

  await card.getByRole('button', { name: /^Remove / }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Remove plugin', exact: true }).click()
  await confirmed(page, `Plugin ${REWRITE_BODY} removed. A Traefik restart is required for changes to take effect.`)
  await expect(installed.getByRole('listitem', { name: 'rewritebody' })).toHaveCount(0)
  await expect(installed.getByRole('listitem', { name: 'badger' })).toBeVisible()
})

test('the catalogue pages through every plugin', async ({ page }) => {
  const many = Array.from({ length: 30 }, (_, index) => ({
    id: `p${index}`,
    name: `plugin-${index}`,
    displayName: `Plugin ${index}`,
    author: 'example',
    type: 'middleware',
    import: `github.com/example/plugin-${index}`,
    summary: 'Does a thing.',
    latestVersion: 'v1.0.0',
    stars: index,
    isInstalled: false,
  }))
  await page.route('**/api/plugins/catalogue', (route) =>
    route.fulfill({ status: 200, contentType: 'application/json', body: JSON.stringify(many) }),
  )

  await open(page, '/plugins/catalogue', 'Plugins')
  const catalogue = page.getByRole('list', { name: 'Plugin catalogue' })
  const pages = page.getByRole('navigation', { name: 'Catalogue pages' })
  await expect(catalogue.getByRole('listitem')).toHaveCount(24)
  await expect(catalogue.getByRole('listitem').first()).toHaveAccessibleName('Plugin 29')
  await expect(pages).toContainText('of 30 items')
  await checkScreen(page)

  await pages.getByRole('button', { name: 'Next page' }).click()
  await expect(catalogue.getByRole('listitem')).toHaveCount(6)
  await expect(catalogue.getByRole('listitem').first()).toHaveAccessibleName('Plugin 5')
  await expect(pages.getByRole('button', { name: 'Next page' })).toBeDisabled()

  await pages.getByRole('button', { name: 'Previous page' }).click()
  await expect(catalogue.getByRole('listitem').first()).toHaveAccessibleName('Plugin 29')
})

test('a catalogue out of reach is explained and can be tried again', async ({ page }) => {
  let reachable = false
  expectRefusal(page, 500, /\/api\/plugins\/catalogue$/)
  await page.route('**/api/plugins/catalogue', (route) =>
    reachable
      ? route.continue()
      : route.fulfill({
          status: 500,
          contentType: 'application/json',
          body: JSON.stringify({ error: { message: 'The plugin catalogue could not be fetched.' } }),
        }),
  )

  await open(page, '/plugins/catalogue', 'Plugins')
  await expect(page.getByText('The plugin catalogue is out of reach')).toBeVisible()
  await expect(page.getByText('Installed plugins keep working')).toBeVisible()
  await checkScreen(page)

  reachable = true
  await page.getByRole('button', { name: 'Try again' }).click()
  await expect(page.getByRole('list', { name: 'Plugin catalogue' })).toContainText('Geo Block')
  await expect(page.getByText('The plugin catalogue is out of reach')).toHaveCount(0)
})
