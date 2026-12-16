import { confirmed, choose, expect, open, test, unique } from './fixtures'

test("Pangolin's services are shown read only", async ({ page }) => {
  await open(page, '/services', 'Services')
  const row = page.getByRole('table', { name: 'Services' }).getByRole('row', { name: /2-grafana-service/ })
  await expect(row).toContainText('From Pangolin')
  await row.getByRole('link').click()
  await expect(page.getByRole('heading', { level: 1, name: '2-grafana-service' })).toBeVisible()
  await expect(page.getByRole('region', { name: 'Configuration of 2-grafana-service' })).toContainText(
    'http://10.0.0.13:3000',
  )
  await expect(page.getByRole('button', { name: 'Save service' })).toHaveCount(0)
})

test('make a service, save a change and delete it', async ({ page }) => {
  const name = unique('e2e-backend')
  await open(page, '/services', 'Services')
  await page.getByRole('link', { name: 'New service' }).click()
  const form = page.getByRole('form', { name: 'New service' })
  await form.getByRole('textbox', { name: 'Name' }).fill(name)
  await choose(form, page, 'Type', 'Load balancer')
  await form.getByRole('button', { name: 'Use the example' }).click()
  await form.getByRole('button', { name: 'Create service' }).click()
  await expect(page.getByRole('heading', { level: 1, name })).toBeVisible()

  const edit = page.getByRole('form', { name: 'Service' })
  await edit.getByRole('textbox', { name: 'Configuration' }).fill('{"servers": [{"url": "http://10.0.0.99:8080"}]}')
  await edit.getByRole('button', { name: 'Save service' }).click()
  await confirmed(page, `${name} saved`)

  await page.getByRole('navigation', { name: 'Breadcrumb' }).getByRole('link', { name: 'Services' }).click()
  const row = page.getByRole('table', { name: 'Services' }).getByRole('row', { name: new RegExp(name) })
  await expect(row).toContainText('Made here')
  await row.getByRole('link').click()
  await page.getByRole('button', { name: 'Delete' }).click()
  await page.getByRole('alertdialog', { name: `Delete ${name}?` }).getByRole('button', { name: 'Delete service' }).click()
  await expect(page).toHaveURL(/\/services$/)
  await expect(page.getByRole('table', { name: 'Services' }).getByRole('row', { name: new RegExp(name) })).toHaveCount(0)
})
