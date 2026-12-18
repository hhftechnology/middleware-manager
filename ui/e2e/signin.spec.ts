import { checkScreen, expect, expectRefusal, test } from './fixtures'
import { adminToken } from '../e2e-token'

// This file signs in through the page, so it sends no token of its own.
test.use({ extraHTTPHeaders: {} })

test('signing in with the admin token opens the app, and nothing opens without it', async ({ page }) => {
  expectRefusal(page, 401, /\/api\/auth\/login$/)
  expect((await page.request.get('/api/datasource')).status()).toBe(401)

  await page.goto('/')
  await expect(page.getByRole('heading', { level: 1, name: 'Sign in to Middleware Manager' })).toBeVisible()
  await checkScreen(page)

  const token = page.getByLabel('Admin token')
  await token.fill('not-the-admin-token')
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page.getByText('That admin token is not right.')).toBeVisible()

  await token.fill(adminToken)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page.getByRole('heading', { level: 1, name: 'Dashboard' })).toBeVisible()

  const session = (await page.context().cookies()).find((cookie) => cookie.name === 'mm_session')
  expect(session).toMatchObject({ httpOnly: true, sameSite: 'Strict' })
  expect(session?.value).not.toContain(adminToken)
})
