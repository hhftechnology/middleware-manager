import type { Page } from '@playwright/test'

import { expect, checkScreen, open, test } from './fixtures'

/** Presses Tab until the control has focus, as a keyboard user would reach it. */
async function tabTo(page: Page, role: 'link' | 'tab', name: string) {
  const target = page.getByRole(role, { name, exact: true }).and(page.locator(':focus'))
  for (let presses = 0; presses < 40; presses += 1) {
    await page.keyboard.press('Tab')
    if ((await target.count()) > 0) return
  }
  throw new Error(`Tab never reached the ${role} "${name}".`)
}

test('the main menu marks where you are and reaches every screen', async ({ page }) => {
  const menu: { link: string; title: string | RegExp; path: RegExp }[] = [
    { link: 'Resources', title: 'Resources', path: /\/resources$/ },
    { link: 'Middlewares', title: 'Middlewares', path: /\/middlewares$/ },
    { link: 'Services', title: 'Services', path: /\/services$/ },
    { link: 'Plugins', title: 'Plugins', path: /\/plugins\/[a-z]+$/ },
    { link: 'Security', title: 'Security', path: /\/security\/[a-z]+$/ },
    { link: 'Traefik', title: 'Traefik live view', path: /\/traefik\/routers$/ },
    { link: 'Settings', title: 'Settings', path: /\/settings$/ },
    { link: 'Dashboard', title: 'Dashboard', path: /\/$/ },
  ]
  await open(page, '/', 'Dashboard')
  const nav = page.getByRole('navigation', { name: 'Main' })
  for (const { link, title, path } of menu) {
    await nav.getByRole('link', { name: link, exact: true }).click()
    await expect(page.getByRole('heading', { level: 1, name: title })).toBeVisible()
    await expect(page).toHaveURL(path)
    await expect(nav.getByRole('link', { name: link, exact: true })).toHaveAttribute('aria-current', 'page')
  }
})

test('the menu and a screen work from the keyboard alone', async ({ page }) => {
  await open(page, '/', 'Dashboard')
  await tabTo(page, 'link', 'Middlewares')
  await page.keyboard.press('Enter')
  await expect(page.getByRole('heading', { level: 1, name: 'Middlewares' })).toBeVisible()

  await tabTo(page, 'link', 'New middleware')
  await page.keyboard.press('Enter')
  await expect(page.getByRole('heading', { level: 1, name: 'New middleware' })).toBeVisible()
  await page.goBack()
  await expect(page.getByRole('heading', { level: 1, name: 'Middlewares' })).toBeVisible()

  await page.getByRole('navigation', { name: 'Main' }).getByRole('link', { name: 'Traefik' }).focus()
  await page.keyboard.press('Enter')
  await expect(page.getByRole('heading', { level: 1, name: 'Traefik live view' })).toBeVisible()
  await tabTo(page, 'tab', 'Routers')
  await page.keyboard.press('ArrowRight')
  await page.keyboard.press('Enter')
  await expect(page).toHaveURL(/\/traefik\/services$/)
  await expect(page.getByRole('tab', { name: 'Services' })).toBeFocused()
})

test('the theme switch changes the page and is remembered', async ({ page }) => {
  await open(page, '/', 'Dashboard')
  const html = page.locator('html')
  const startsDark = /\bdark\b/.test((await html.getAttribute('class')) ?? '')
  const nav = page.getByRole('navigation', { name: 'Main' })
  await nav.getByRole('button', { name: startsDark ? 'Light mode' : 'Dark mode' }).click()
  await expect(html).toHaveClass(startsDark ? /^(?!.*\bdark\b)/ : /\bdark\b/)
  await checkScreen(page)

  await page.reload()
  await expect(page.getByRole('heading', { level: 1, name: 'Dashboard' })).toBeVisible()
  await expect(html).toHaveClass(startsDark ? /^(?!.*\bdark\b)/ : /\bdark\b/)
  await expect(nav.getByRole('button', { name: startsDark ? 'Dark mode' : 'Light mode' })).toBeVisible()
})

test('an unknown address says so and leads back', async ({ page }) => {
  await open(page, '/no-such-page', 'Page not found')
  await expect(page.getByText('There is no page at this address.')).toBeVisible()
  await page.getByRole('link', { name: 'Go to the dashboard' }).click()
  await expect(page.getByRole('heading', { level: 1, name: 'Dashboard' })).toBeVisible()
  await expect(page).toHaveURL(/\/$/)
})

test('the brand leads the rail, collapses to its mark, and its icons are served', async ({ page, request }) => {
  await open(page, '/', 'Dashboard')
  await expect(page).toHaveTitle('Dashboard · middleware-manager')
  const nav = page.getByRole('navigation', { name: 'Main' })
  await expect(nav.getByText('middleware-manager', { exact: true })).toBeVisible()
  const docs = nav.getByRole('link', { name: 'Documentation (opens in new tab)' })
  await expect(docs).toHaveAttribute('target', '_blank')
  await expect(docs).toHaveAttribute('rel', 'noopener noreferrer')
  await checkScreen(page)

  await nav.getByRole('button', { name: 'Collapse' }).click()
  await expect(nav.getByText('middleware-manager', { exact: true })).toHaveCount(0)
  await expect(nav.getByRole('link', { name: 'middleware-manager dashboard' })).toBeVisible()
  await expect(docs).toBeVisible()
  await checkScreen(page)

  const assets: [string, RegExp][] = [
    ['/favicon.svg', /image\/svg\+xml/],
    ['/logo.svg', /image\/svg\+xml/],
    ['/apple-touch-icon.png', /image\/png/],
    ['/icon-192.png', /image\/png/],
    ['/icon-512.png', /image\/png/],
    ['/manifest.json', /application\/json/],
  ]
  for (const [path, type] of assets) {
    const response = await request.get(path)
    expect(response.status(), path).toBe(200)
    expect(response.headers()['content-type'], path).toMatch(type)
  }
  const manifest = await (await request.get('/manifest.json')).json()
  expect(manifest.name).toBe('middleware-manager')
})
