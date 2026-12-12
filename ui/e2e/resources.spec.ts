import type { Page } from '@playwright/test'

import { confirmed, expect, expectAccessible, open, send, test } from './fixtures'

interface Listed {
  host: string
  status: string
}

async function listed(page: Page, status: 'active' | 'disabled' | 'all') {
  return (await (await page.request.get(`/api/resources?status=${status}`)).json()) as Listed[] | null
}

async function pointPangolinAt(page: Page, url: string) {
  await send(page, 'PUT', '/api/datasource/pangolin', {
    type: 'pangolin',
    url,
    basic_auth: { username: '', password: '' },
    bearer_token: '',
  })
}

async function pangolinURL(page: Page) {
  const sources = (await (await page.request.get('/api/datasource')).json()) as {
    sources: Record<string, { url: string }>
  }
  return sources.sources.pangolin.url
}

test('the list filters by host, sorts and opens a resource', async ({ page }) => {
  await open(page, '/resources', 'Resources')
  const table = page.getByRole('table', { name: 'Resources' })
  await expect(table.getByRole('link', { name: 'grafana.example.com' })).toBeVisible()

  await table.getByRole('button', { name: 'Sort by Host' }).click()
  await table.getByRole('button', { name: 'Sorted by Host, ascending' }).click()
  await expect(table.getByRole('columnheader', { name: 'Host' })).toHaveAttribute('aria-sort', 'descending')
  await expect(table.getByRole('link').first()).toHaveText('vault.example.com')

  const filter = page.getByRole('searchbox', { name: 'Filter by host or router' })
  await filter.fill('grafana')
  await expect(table.getByRole('link')).toHaveText(['grafana.example.com'])
  await filter.fill('nothing like this')
  await expect(table).toContainText('No resource matches that filter.')
  await filter.fill('')

  // A press anywhere on the row opens it, as the host link does.
  await table.getByRole('row', { name: /grafana\.example\.com/ }).getByRole('cell').nth(1).click()
  await expect(page.getByRole('heading', { level: 1, name: 'grafana.example.com' })).toBeVisible()
  await expect(page).toHaveURL(/\/resources\/[^/]+\/middlewares$/)
})

test.describe('a resource Pangolin stops publishing', () => {
  let original: string

  test.beforeEach(async ({ page }) => {
    original = await pangolinURL(page)
  })

  test.afterEach(async ({ page }) => {
    await pointPangolinAt(page, original)
    await expect
      .poll(async () => (await listed(page, 'active'))?.some((resource) => resource.host === 'grafana.example.com'))
      .toBe(true)
  })

  test('is marked disabled, kept until asked, then deleted', async ({ page }) => {
    await pointPangolinAt(page, original.replace(/\/api\/v1\/?$/, '/without-grafana/api/v1'))
    await expect
      .poll(async () => (await listed(page, 'disabled'))?.map((resource) => resource.host))
      .toEqual(['grafana.example.com'])

    await open(page, '/resources', 'Resources')
    const table = page.getByRole('table', { name: 'Resources' })
    await expect(table.getByRole('link', { name: 'app.example.com' })).toBeVisible()
    await expect(table.getByRole('link', { name: 'grafana.example.com' })).toHaveCount(0)

    await page.getByRole('radio', { name: 'Disabled' }).click()
    await expect(page).toHaveURL(/\?status=disabled$/)
    await expect(table.getByRole('link')).toHaveText(['grafana.example.com'])
    await expect(table.getByRole('row', { name: /grafana/ })).toContainText('Disabled')
    await page.getByRole('radio', { name: 'All' }).click()
    await expect(table.getByRole('link', { name: 'grafana.example.com' })).toBeVisible()
    await expect(table.getByRole('link', { name: 'app.example.com' })).toBeVisible()
    await expectAccessible(page)

    await page.getByRole('button', { name: 'Delete disabled' }).click()
    const dialog = page.getByRole('alertdialog', { name: 'Delete 1 disabled resource?' })
    await expect(dialog).toContainText('This cannot be undone.')
    await dialog.getByRole('button', { name: 'Delete disabled resources' }).click()
    await confirmed(page, 'Deleted 1 disabled resource')
    await expect(table.getByRole('link', { name: 'grafana.example.com' })).toHaveCount(0)
    await expect(page.getByRole('button', { name: 'Delete disabled' })).toHaveCount(0)
    expect((await listed(page, 'disabled')) ?? []).toEqual([])
  })
})
