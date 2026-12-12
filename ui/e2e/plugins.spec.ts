import { confirmed, expect, expectAccessible, expectRefusal, open, test } from './fixtures'

const REWRITE_BODY = 'github.com/example/rewritebody'

interface InstalledPlugin {
  moduleName: string
  isInstalled: boolean
}

test.afterEach(async ({ page }) => {
  const plugins = (await (await page.request.get('/api/plugins')).json()) as InstalledPlugin[] | null
  for (const plugin of plugins ?? []) {
    if (plugin.isInstalled && plugin.moduleName === REWRITE_BODY) {
      await page.request.delete('/api/plugins/remove', { data: { moduleName: plugin.moduleName } })
    }
  }
})

test('a plugin is found in the catalogue, installed and removed, with the restart reminder', async ({ page }) => {
  await open(page, '/plugins/catalogue', 'Plugins')
  const catalogue = page.getByRole('table', { name: 'Plugin catalogue' })
  const search = page.getByRole('textbox', { name: 'Search the catalogue' })

  await expect(catalogue.getByRole('row').nth(1)).toContainText('Rewrite Body')
  await search.fill('country')
  await expect(catalogue.getByRole('row')).toHaveCount(2)
  await expect(catalogue).toContainText('Geo Block')
  await search.fill('nothing like this')
  await expect(catalogue).toContainText('No plugin matches that search.')
  await search.fill('')

  await page.getByRole('button', { name: 'Install Rewrite Body' }).click()
  await confirmed(page, `Plugin ${REWRITE_BODY} configured. A Traefik restart is required to load the plugin.`)
  await expect(catalogue.getByRole('row', { name: /Rewrite Body/ })).toContainText('Installed')
  await expect(page.getByRole('button', { name: 'Install Rewrite Body' })).toHaveCount(0)

  await page.getByRole('tab', { name: 'Installed' }).click()
  await expect(page).toHaveURL(/\/plugins\/installed$/)
  // Pangolin cannot say which plugins Traefik loaded, so the reminder covers any change.
  await expect(page.getByText('Restart Traefik after a plugin change')).toBeVisible()
  const installed = page.getByRole('table', { name: 'Installed plugins' })
  const row = installed.getByRole('row', { name: new RegExp(REWRITE_BODY) })
  await expect(row).toContainText('In the static configuration')
  await expectAccessible(page)

  await row.getByRole('button', { name: /^Remove / }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Remove plugin', exact: true }).click()
  await confirmed(page, `Plugin ${REWRITE_BODY} removed. A Traefik restart is required for changes to take effect.`)
  await expect(installed.getByRole('row', { name: new RegExp(REWRITE_BODY) })).toHaveCount(0)
  await expect(page.getByText('Restart Traefik after a plugin change')).toHaveCount(0)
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
  await expectAccessible(page)

  reachable = true
  await page.getByRole('button', { name: 'Try again' }).click()
  await expect(page.getByRole('table', { name: 'Plugin catalogue' })).toContainText('Geo Block')
  await expect(page.getByText('The plugin catalogue is out of reach')).toHaveCount(0)
})
