import { expect, open, test } from './fixtures'

test('the overview blocks are as tall as what they hold, not the window', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 1200 })
  await open(page, '/', 'Overview')
  const source = await page.getByRole('heading', { level: 2, name: 'Data source' }).boundingBox()
  const traefik = await page.getByRole('heading', { level: 2, name: 'Traefik' }).boundingBox()
  if (!source || !traefik) throw new Error('The overview headings are not on screen.')
  // The data source block holds its name and address, about 100px under its heading.
  expect(traefik.y - source.y).toBeLessThan(160)
})
