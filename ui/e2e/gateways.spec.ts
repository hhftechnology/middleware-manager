import { checkScreen, choose, confirmed, expect, makeMiddleware, open, resourceId, routerMiddlewares, test, unique } from './fixtures'

/**
 * The fake Pangolin serves browser gateway 9 (SSH) as Pangolin 1.28.3 does:
 * the page, its assets and the SSH session path, three routers on one host.
 */
const HOST = 'ssh.example.com'
const ROUTERS = ['bg-r9-ui-router', 'bg-r9-assets-router', 'bg-r9-ssh-router']

test('a browser gateway is one row that opens to its three routers', async ({ page }) => {
  await open(page, '/resources', 'Resources')
  const table = page.getByRole('table', { name: 'Resources' })
  await expect(table.getByRole('link', { name: HOST, exact: true })).toHaveCount(1)
  await expect(table.getByText('Browser gateway, SSH, 3 routers')).toBeVisible()

  // Every Pangolin resource is one row: app, grafana, docs, docs-api, vault and the gateway.
  const listed = (await (await page.request.get('/api/resources?status=active')).json()) as { group_key: string; id: string }[]
  const logical = new Set(listed.map((resource) => resource.group_key || resource.id))
  await expect(table.locator('tbody > tr').filter({ has: page.getByRole('link') })).toHaveCount(logical.size)

  await table.getByRole('button', { name: `Expand ${HOST}` }).click()
  const routers = page.getByRole('table', { name: `Routers of ${HOST}` })
  await expect(routers.getByRole('link')).toHaveText(['Gateway page', 'SSH connection', 'Page assets'])
  await checkScreen(page)

  await routers.getByRole('link', { name: 'SSH connection' }).click()
  await expect(page.getByText('Browser gateway: SSH connection')).toBeVisible()
  await expect(page.getByRole('table', { name: 'Routers of this gateway' }).getByText('(this router)')).toBeVisible()
  await checkScreen(page)
})

test('apply a middleware to every router of the gateway, then remove it from every router', async ({ page }) => {
  const name = unique('E2E gateway limit')
  const middleware = await makeMiddleware(page, name, 'rateLimit', { average: 20, burst: 40 })
  const id = await resourceId(page, HOST)
  await open(page, `/resources/${id}/middlewares`, HOST)

  const form = page.getByRole('form', { name: 'Apply a middleware to every router of this gateway' })
  await choose(form, page, 'Middleware for every router', name)
  await expect(form.getByText(`Adds ${name} to Gateway page, SSH connection and Page assets.`)).toBeVisible()
  // The preview changed nothing.
  for (const router of ROUTERS) expect(await routerMiddlewares(page, router)).not.toContain(middleware)

  await form.getByRole('button', { name: 'Apply to 3 routers' }).click()
  await confirmed(page, `Added ${name} to 3 routers`)
  for (const router of ROUTERS) await expect.poll(() => routerMiddlewares(page, router)).toContain(middleware)
  // Pangolin's own middlewares stay on each router.
  await expect.poll(() => routerMiddlewares(page, 'bg-r9-ssh-router')).toContain('badger')
  expect(await routerMiddlewares(page, '1-app-router')).not.toContain(middleware)

  const coverage = page.getByRole('table', { name: 'Middlewares across this gateway' })
  await expect(coverage.getByText('Every router (3)')).toBeVisible()
  await page.getByRole('button', { name: `Remove ${name} from every router` }).click()
  const dialog = page.getByRole('alertdialog', { name: `Remove ${name} from this gateway?` })
  await dialog.getByRole('button', { name: 'Remove from 3 routers' }).click()
  await confirmed(page, `Removed ${name} from 3 routers`)
  for (const router of ROUTERS) await expect.poll(() => routerMiddlewares(page, router)).not.toContain(middleware)
  await page.request.delete(`/api/middlewares/${middleware}`)
})

test('apply crowdsec@file from Traefik to every router of the gateway, then remove it', async ({ page }) => {
  const id = await resourceId(page, HOST)
  await open(page, `/resources/${id}/middlewares`, HOST)

  const form = page.getByRole('form', { name: 'Apply a middleware to every router of this gateway' })
  await choose(form, page, 'Middleware for every router', 'crowdsec@file')
  await expect(form.getByText('Adds crowdsec@file to Gateway page, SSH connection and Page assets.')).toBeVisible()
  await form.getByRole('button', { name: 'Apply to 3 routers' }).click()
  await confirmed(page, 'Added crowdsec@file to 3 routers')
  // The session path and the assets are covered, not only the page.
  for (const router of ROUTERS) await expect.poll(() => routerMiddlewares(page, router)).toContain('crowdsec@file')

  const coverage = page.getByRole('table', { name: 'Middlewares across this gateway' })
  await expect(coverage.getByRole('row', { name: /crowdsec@file/ }).getByText('Every router (3)')).toBeVisible()
  await page.getByRole('button', { name: 'Remove crowdsec@file from every router' }).click()
  const dialog = page.getByRole('alertdialog', { name: 'Remove crowdsec@file from this gateway?' })
  await dialog.getByRole('button', { name: 'Remove from 3 routers' }).click()
  await confirmed(page, 'Removed crowdsec@file from 3 routers')
  for (const router of ROUTERS) await expect.poll(() => routerMiddlewares(page, router)).not.toContain('crowdsec@file')
})
