import { confirmed, choose, expect, makeMiddleware, open, resourceId, routerMiddlewares, traefikRouter, test, unique } from './fixtures'

/** The app resource, and the router Pangolin gives it. */
const HOST = 'app.example.com'
const ROUTER = '1-app-router'

test('attach a middleware, see it reach Traefik, and take it off', async ({ page }) => {
  const name = unique('E2E limit')
  const middleware = await makeMiddleware(page, name, 'rateLimit', { average: 50, burst: 100 })
  const id = await resourceId(page, HOST)
  await open(page, `/resources/${id}/middlewares`, HOST)

  const form = page.getByRole('form', { name: 'Add a middleware', exact: true })
  await choose(form, page, 'Middleware', name)
  await form.getByRole('textbox', { name: 'Priority' }).fill('250')
  await form.getByRole('button', { name: 'Add middleware' }).click()
  await confirmed(page, `Added ${name}`)
  const attached = page.getByRole('table', { name: 'Middlewares on this resource' })
  await expect(attached.getByRole('link', { name })).toBeVisible()
  await expect.poll(() => routerMiddlewares(page, ROUTER)).toContain(middleware)
  await expect.poll(() => routerMiddlewares(page, ROUTER)).toContain('badger')

  await page.getByRole('button', { name: `Remove ${name}` }).click()
  await confirmed(page, `Removed ${name}`)
  await expect.poll(() => routerMiddlewares(page, ROUTER)).not.toContain(middleware)
  await page.request.delete(`/api/middlewares/${middleware}`)
})

test('add a middleware another provider defines, by its full name', async ({ page }) => {
  const id = await resourceId(page, HOST)
  await open(page, `/resources/${id}/middlewares`, HOST)
  const form = page.getByRole('form', { name: 'Add a middleware from another provider' })
  await choose(form, page, 'Traefik middleware', 'crowdsec@file')
  await form.getByRole('button', { name: 'Add middleware' }).click()
  await confirmed(page, 'Added crowdsec@file')
  await expect.poll(() => routerMiddlewares(page, ROUTER)).toContain('crowdsec@file')

  await page.getByRole('button', { name: 'Remove crowdsec@file' }).click()
  await confirmed(page, 'Removed crowdsec@file')
  await expect.poll(() => routerMiddlewares(page, ROUTER)).not.toContain('crowdsec@file')
})

test("send the traffic to a service made here, then back to Pangolin's", async ({ page }) => {
  const name = unique('e2e-mirror')
  const made = await page.request.post('/api/services', {
    data: { name, type: 'loadBalancer', config: { servers: [{ url: 'http://10.0.0.98:80' }] } },
  })
  const service = ((await made.json()) as { id: string }).id
  const id = await resourceId(page, HOST)
  await open(page, `/resources/${id}/service`, HOST)
  await expect(page.getByText("Pangolin's service")).toBeVisible()

  const form = page.getByRole('form', { name: 'Use another service' })
  await choose(form, page, 'Use another service', name)
  await form.getByRole('button', { name: 'Use this service' }).click()
  await confirmed(page, `Traffic now goes to ${name}`)
  await expect.poll(async () => (await traefikRouter(page, ROUTER)).service).toBe(service)

  await page.getByRole('button', { name: "Use Pangolin's service" }).click()
  await confirmed(page, "Back to Pangolin's service")
  await expect.poll(async () => (await traefikRouter(page, ROUTER)).service).toBe('1-app-service')
  await page.request.delete(`/api/services/${service}`)
})

test('set the router priority and request headers', async ({ page }) => {
  const id = await resourceId(page, HOST)
  await open(page, `/resources/${id}/router`, HOST)

  const priority = page.getByRole('form', { name: 'Router priority' })
  const box = priority.getByRole('textbox', { name: 'Router priority' })
  const before = await box.inputValue()
  await box.fill('321')
  await priority.getByRole('button', { name: 'Save priority' }).click()
  await confirmed(page, 'Router priority saved')
  await expect.poll(async () => (await traefikRouter(page, ROUTER)).priority).toBe(321)

  const headers = page.getByRole('form', { name: 'Request headers' })
  await headers.getByRole('textbox', { name: 'Headers to add' }).fill('X-E2E: yes\nnot a header')
  await headers.getByRole('button', { name: 'Save headers' }).click()
  await expect(headers.getByText('Line 2 is not a header. Write it as Name: value.')).toBeVisible()
  await headers.getByRole('textbox', { name: 'Headers to add' }).fill('X-E2E: yes')
  await headers.getByRole('button', { name: 'Save headers' }).click()
  await confirmed(page, 'Request headers saved')

  await headers.getByRole('textbox', { name: 'Headers to add' }).fill('')
  await headers.getByRole('button', { name: 'Save headers' }).click()
  await box.fill(before)
  await priority.getByRole('button', { name: 'Save priority' }).click()
  await expect.poll(async () => String((await traefikRouter(page, ROUTER)).priority ?? '')).toBe(before)
})
