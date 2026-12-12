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

test("the dashboard lays out Traefik's overview as Traefik's own dashboard does", async ({ page }) => {
  await open(page, '/', 'Dashboard')
  const entrypoints = page.locator('[data-block="Entry points"]')
  await expect(entrypoints.getByText(':443')).toBeVisible()
  const http = page.locator('[data-block="HTTP"]')
  await expect(http.getByRole('img', { name: 'HTTP routers: 4 in all, 4 fine, 0 with warnings, 0 with errors' })).toBeVisible()
  await expect(page.locator('[data-block="UDP"]').getByRole('heading')).toHaveText(['UDP', 'Routers', 'Services'])
  await expect(page.locator('[data-block="Features"]').getByText('Prometheus')).toBeVisible()
  await expect(page.getByRole('list', { name: 'Providers' }).getByRole('listitem')).toHaveText(['Docker', 'File', 'HTTP'])
  await checkScreen(page)
  await http.getByRole('link', { name: 'Explore' }).first().click()
  await expect(page).toHaveURL(/\/traefik\/routers$/)
})
