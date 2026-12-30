import { checkScreen, expect, open, test } from './fixtures'

test('the dashboard blocks are as tall as what they hold, not the window', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 1200 })
  await open(page, '/', 'Dashboard')
  const source = await page.getByRole('heading', { level: 2, name: 'Data source' }).boundingBox()
  const next = await page.getByRole('heading', { level: 2, name: 'Entry points' }).boundingBox()
  if (!source || !next) throw new Error('The dashboard headings are not on screen.')
  // The data source block holds its name and address, about 100px under its heading.
  expect(next.y - source.y).toBeLessThan(160)
})

test("the dashboard shows Traefik's overview as one table of how each kind stands", async ({ page }) => {
  await open(page, '/', 'Dashboard')
  const entrypoints = page.locator('[data-block="Entry points"]')
  await expect(entrypoints.getByText(':443')).toBeVisible()
  const health = page.getByRole('table', { name: 'Traefik health' })
  const httpRouters = health.getByRole('row').filter({ has: page.getByRole('link', { name: 'HTTP routers' }) })
  await expect(httpRouters.getByRole('cell')).toHaveText(['HTTP routers', '4', '0', '0', 'All fine'])
  // UDP has no middlewares in Traefik, so it has no row for them.
  await expect(health.getByRole('link', { name: 'UDP middlewares' })).toHaveCount(0)
  await expect(page.locator('[data-block="Features"]').getByText('Prometheus')).toBeVisible()
  await expect(page.getByRole('list', { name: 'Providers' }).getByRole('listitem')).toHaveText(['Docker', 'File', 'HTTP'])
  await checkScreen(page)
  await health.getByRole('link', { name: 'HTTP routers' }).click()
  await expect(page).toHaveURL(/\/traefik\/routers$/)
})
