import { expect, open, test } from './fixtures'

test('phone users can read the plugin warning and reach its action', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  await page.route('**/api/mtls/plugin/check', (route) =>
    route.fulfill({ json: { installed: false, plugin_name: 'mtlswhitelist', version: '', status: 'missing' } }),
  )
  await open(page, '/security/mtls', 'Security')
  const message = page.getByText('Resources with mutual TLS need it', { exact: false })
  const action = page.getByRole('button', { name: "Install HHF Technology's build" })
  await expect(message).toBeVisible()
  await action.focus()
  await expect(action).toBeFocused()
  const copy = await message.boundingBox()
  const button = await action.boundingBox()
  if (!copy || !button) throw new Error('the banner is not laid out')
  expect(copy.width).toBeGreaterThan(200)
  expect(button.y).toBeGreaterThanOrEqual(copy.y + copy.height)
  expect(button.x + button.width).toBeLessThanOrEqual(390)
})

test('long router values stay inside their cells and disabled status is reachable', async ({ page }) => {
  const name = 'gateway-' + 'a'.repeat(70) + '@http'
  await page.route('**/api/traefik/routers', (route) =>
    route.fulfill({ json: [{ name, provider: 'http', rule: 'Host(' + name + ')', middlewares: [name], service: name, status: 'disabled' }] }),
  )
  for (const width of [390, 1440]) {
    await page.setViewportSize({ width, height: 900 })
    await open(page, '/traefik/routers', 'Traefik')
    const row = page.getByRole('row').filter({ hasText: name })
    const status = row.getByText('Disabled')
    await expect(status).toBeVisible()
    await status.scrollIntoViewIfNeeded()
    await expect(status).toBeInViewport({ ratio: 1 })
    expect(await row.locator('td').evaluateAll((cells) =>
      cells.filter((cell) => cell.scrollWidth > cell.clientWidth + 1).map((cell) => cell.textContent),
    )).toEqual([])
  }
})
