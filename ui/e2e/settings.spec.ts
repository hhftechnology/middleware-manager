import { createServer } from 'node:http'
import type { AddressInfo } from 'node:net'

import type { Page } from '@playwright/test'

import { confirmed, expect, checkScreen, expectRefusal, open, send, test } from './fixtures'

interface Source {
  type: string
  url: string
  basic_auth: { username: string }
}

interface Sources {
  active_source: string
  sources: Record<string, Source>
}

async function sources(page: Page) {
  return (await (await page.request.get('/api/datasource')).json()) as Sources
}

async function staticConfigPath(page: Page) {
  return ((await (await page.request.get('/api/plugins/configpath')).json()) as { path: string }).path
}

/** A local data source that answers every request with status 500. */
async function failingSource() {
  let calls = 0
  const server = createServer((_request, response) => {
    calls += 1
    response.writeHead(500).end()
  })
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve))
  const { port } = server.address() as AddressInfo
  return {
    url: `http://127.0.0.1:${port}`,
    calls: () => calls,
    close: () => new Promise<void>((resolve) => server.close(() => resolve())),
  }
}

/** A data source's block: its heading and everything up to the next block. */
function block(page: Page, label: string) {
  return page
    .getByRole('heading', { level: 2, name: label, exact: true })
    .locator('xpath=ancestor::div[.//button[normalize-space()="Test the saved connection"]][1]')
}

let saved: Sources
let savedPath: string

test.beforeEach(async ({ page }) => {
  saved = await sources(page)
  savedPath = await staticConfigPath(page)
})

test.afterEach(async ({ page }) => {
  for (const [name, source] of Object.entries(saved.sources)) {
    await send(page, 'PUT', `/api/datasource/${name}`, {
      type: source.type,
      url: source.url,
      basic_auth: { username: source.basic_auth.username, password: '' },
      bearer_token: '',
    })
  }
  await send(page, 'PUT', '/api/datasource/active', { name: saved.active_source })
  await send(page, 'PUT', '/api/plugins/configpath', { path: savedPath })
})

test('a connection test answers with success or the reason it failed (#110)', async ({ page }) => {
  await open(page, '/settings', 'Settings')
  const pangolin = block(page, 'Pangolin')
  await expect(pangolin.getByText('In use')).toBeVisible()
  await pangolin.getByRole('button', { name: 'Test the saved connection' }).click()
  await expect(pangolin.getByText('Connected')).toBeVisible()
  await expect(pangolin.getByText('Connection test successful')).toBeVisible()

  await page.getByRole('button', { name: 'Edit Traefik settings' }).click()
  const traefik = block(page, 'Traefik')
  await traefik.getByRole('button', { name: 'Test the saved connection' }).click()
  await expect(traefik.getByText('Connected')).toBeVisible()

  // A source that answers at once with an error: the test fails, and says so
  // as an answer. The failure comes from a server this test runs, so it does
  // not wait on the service's own five-second connection budget.
  const failing = await failingSource()
  try {
    expectRefusal(page, 502, /\/api\/datasource\/pangolin\/test$/)
    const form = page.getByRole('form', { name: 'Pangolin connection' })
    await form.getByRole('textbox', { name: 'Address' }).fill(`${failing.url}/api/v1`)
    await form.getByRole('button', { name: 'Save Pangolin settings' }).click()
    await confirmed(page, 'Pangolin settings saved')
    await pangolin.getByRole('button', { name: 'Test the saved connection' }).click()
    await expect(pangolin.getByText('Could not connect')).toBeVisible({ timeout: 8_000 })
    await expect(pangolin.getByText('Connection test failed: the data source answered with status 500.')).toBeVisible()
    expect(failing.calls()).toBeGreaterThan(0)
  } finally {
    await failing.close()
  }
  await expect(pangolin.getByText('Connected', { exact: true })).toHaveCount(0)
  await checkScreen(page)
})

test('a saved address and sign-in come back, with the secret kept out of the form', async ({ page }) => {
  await open(page, '/settings', 'Settings')
  await page.getByRole('button', { name: 'Edit Traefik settings' }).click()
  const form = page.getByRole('form', { name: 'Traefik connection' })
  await form.getByRole('textbox', { name: 'User name' }).fill('reader')
  await form.getByLabel('Password').fill('not-a-real-password')
  await form.getByRole('button', { name: 'Save Traefik settings' }).click()
  await confirmed(page, 'Traefik settings saved')

  await page.reload()
  await page.getByRole('button', { name: 'Edit Traefik settings' }).click()
  const reloaded = page.getByRole('form', { name: 'Traefik connection' })
  await expect(reloaded.getByRole('textbox', { name: 'User name' })).toHaveValue('reader')
  await expect(reloaded.getByLabel('Password')).toHaveValue('')
  await expect(reloaded.getByText('Saved. Leave empty to keep it.')).toBeVisible()
  const stored = await sources(page)
  expect(JSON.stringify(stored)).not.toContain('not-a-real-password')

  // The address is required, so the save button waits for one.
  await reloaded.getByRole('textbox', { name: 'Address' }).fill('')
  await expect(reloaded.getByRole('button', { name: 'Save Traefik settings' })).toBeDisabled()
})

test('the static configuration path is changed, and one outside its folder is refused', async ({ page }) => {
  await open(page, '/settings', 'Settings')
  const form = page.getByRole('form', { name: 'Traefik static configuration' })
  const field = form.getByRole('textbox', { name: 'Static configuration file' })
  await expect(field).toHaveValue(savedPath)

  expectRefusal(page, 400, /\/api\/plugins\/configpath$/)
  await field.fill('/etc/passwd')
  await form.getByRole('button', { name: 'Save path' }).click()
  await expect(form.getByText('Invalid configuration path provided.')).toBeVisible()
  expect(await staticConfigPath(page)).toBe(savedPath)

  const sibling = savedPath.replace(/[^/]+$/, 'traefik-plugins.yml')
  await field.fill(sibling)
  await form.getByRole('button', { name: 'Save path' }).click()
  await confirmed(page, 'Traefik static configuration path saved')
  expect(await staticConfigPath(page)).toBe(sibling)
})

test('a plugin update from the catalogue is listed and applied', async ({ page }) => {
  try {
    await open(page, '/settings', 'Settings')
    const updates = page.getByRole('list', { name: 'Plugin updates' })
    const badger = updates.getByRole('listitem', { name: 'badger' })
    await expect(badger).toContainText('Pangolin (Badger)')
    await expect(badger).toContainText('v1.8.0 to v1.9.0')
    await expect(page.getByRole('heading', { level: 2, name: /Plugin updates/ })).toContainText('1 available')
    await checkScreen(page)

    await badger.getByRole('button', { name: 'Update badger to v1.9.0' }).click()
    await confirmed(page, 'Plugin github.com/fosrl/badger configured. A Traefik restart is required to load the plugin.')
    await expect(page.getByText(/The catalogue has no newer version of the plugins/)).toBeVisible()

    const plugins = (await (await page.request.get('/api/plugins')).json()) as { name: string; installedVersion?: string }[]
    expect(plugins.find((plugin) => plugin.name === 'badger')?.installedVersion).toBe('v1.9.0')
  } finally {
    // Back to the version the static configuration started with.
    await send(page, 'POST', '/api/plugins/install', { moduleName: 'github.com/fosrl/badger', version: 'v1.8.0' })
  }
})
