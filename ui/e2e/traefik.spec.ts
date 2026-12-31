import type { Page } from '@playwright/test'

import { choose, expect, checkScreen, open, test } from './fixtures'

/** The first column of each body row, which names the Traefik object. */
async function names(page: Page, table: string) {
  const rows = page.getByRole('table', { name: table }).getByRole('row')
  const cells = await rows.locator('td:first-child').allTextContents()
  return cells.map((cell) => cell.trim())
}

test('the live view lists, filters and sorts what Traefik runs', async ({ page }) => {
  await open(page, '/traefik', 'Traefik live view')
  await expect(page.getByText('Traefik 3.6.12')).toBeVisible()
  const routers = page.getByRole('table', { name: 'routers' })
  await expect(routers).toContainText('whoami@docker')
  expect(await names(page, 'routers')).toEqual(['whoami@docker', 'whoami-redirect@docker', 'nextcloud@docker', 'api@internal'])

  await routers.getByRole('button', { name: 'Sort by Router' }).click()
  expect((await names(page, 'routers'))[0]).toBe('api@internal')
  await expect(routers.getByRole('columnheader', { name: 'Router' })).toHaveAttribute('aria-sort', 'ascending')
  await routers.getByRole('button', { name: 'Sorted by Router, ascending' }).click()
  await expect(routers.getByRole('columnheader', { name: 'Router' })).toHaveAttribute('aria-sort', 'descending')
  expect((await names(page, 'routers')).at(-1)).toBe('api@internal')
  await expect(routers.getByRole('button', { name: 'Sort by Rule' })).toHaveCount(0)

  const filter = page.getByRole('textbox', { name: 'Filter routers' })
  await filter.fill('nextcloud')
  expect(await names(page, 'routers')).toEqual(['nextcloud@docker'])
  await filter.fill('nothing like this')
  await expect(routers).toContainText('No routers match that filter.')
  await checkScreen(page)
})

test('each kind of Traefik object has its own tab and address', async ({ page }) => {
  await open(page, '/traefik/routers', 'Traefik live view')
  const tabs: { tab: string; path: string; table: string; shows: string }[] = [
    { tab: 'Services', path: '/traefik/services', table: 'services', shows: 'noop@internal' },
    { tab: 'Middlewares', path: '/traefik/middlewares', table: 'middlewares', shows: 'crowdsec@file' },
    { tab: 'Entry points', path: '/traefik/entrypoints', table: 'entry points', shows: 'websecure' },
  ]
  for (const { tab, path, table, shows } of tabs) {
    await page.getByRole('tab', { name: tab }).click()
    await expect(page).toHaveURL(new RegExp(`${path}$`))
    await expect(page.getByRole('table', { name: table })).toContainText(shows)
  }
  await page.goBack()
  await expect(page).toHaveURL(/\/traefik\/middlewares$/)
  await expect(page.getByRole('tab', { name: 'Middlewares' })).toHaveAttribute('aria-selected', 'true')
})

test('on a phone the kinds of Traefik object are a menu, and nothing scrolls sideways', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  await open(page, '/traefik/routers', 'Traefik live view')
  await expect(page.getByRole('tab')).toHaveCount(0)
  await expect(page.getByRole('combobox', { name: 'Traefik objects' })).toHaveText('Routers')
  await choose(page, page, 'Traefik objects', 'Entry points')
  await expect(page).toHaveURL(/\/traefik\/entrypoints$/)
  await expect(page.getByRole('table', { name: 'entry points' })).toContainText('websecure')
  await checkScreen(page)
})
