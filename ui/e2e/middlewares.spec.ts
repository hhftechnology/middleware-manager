import { checkScreen, confirmed, choose, expect, open, test, unique } from './fixtures'

import { MIDDLEWARE_TYPES } from '../src/lib/middlewareTypes'

test('make a middleware, fix what the form flags, rename it and delete it', async ({ page }) => {
  const name = unique('E2E strip')
  await open(page, '/middlewares', 'Middlewares')
  await page.getByRole('link', { name: 'New middleware' }).click()
  await expect(page.getByRole('heading', { level: 1, name: 'New middleware' })).toBeVisible()

  const form = page.getByRole('form', { name: 'New middleware' })
  await form.getByRole('button', { name: 'Create middleware' }).click()
  await expect(form.getByText('Give it a name.')).toBeVisible()
  await expect(form.getByText('Choose a type.')).toBeVisible()

  await form.getByRole('textbox', { name: 'Name' }).fill(name)
  await expect(form.getByText('Give it a name.')).toBeHidden()
  await choose(form, page, 'Type', 'Strip prefix')
  await form.getByRole('button', { name: 'Use the example' }).click()
  await form.getByRole('button', { name: 'Create middleware' }).click()

  await expect(page.getByRole('heading', { level: 1, name })).toBeVisible()
  await expect(page).toHaveURL(/\/middlewares\/[^/]+$/)
  await checkScreen(page)

  const edit = page.getByRole('form', { name: 'Middleware' })
  await edit.getByRole('textbox', { name: 'Name' }).fill(`${name} renamed`)
  await edit.getByRole('button', { name: 'Save middleware' }).click()
  await confirmed(page, `${name} renamed saved`)
  await expect(page.getByRole('heading', { level: 1, name: `${name} renamed` })).toBeVisible()

  await page.getByRole('navigation', { name: 'Breadcrumb' }).getByRole('link', { name: 'Middlewares' }).click()
  await page.getByRole('textbox', { name: 'Filter by name or type' }).fill(`${name} renamed`)
  const row = page.getByRole('table', { name: 'Middlewares' }).getByRole('row', { name: new RegExp(name) })
  await expect(row).toContainText('Strip prefix')
  await row.getByRole('link').click()

  await page.getByRole('button', { name: 'Delete' }).click()
  const dialog = page.getByRole('alertdialog', { name: `Delete ${name} renamed?` })
  await dialog.getByRole('button', { name: 'Delete middleware' }).click()
  await expect(page).toHaveURL(/\/middlewares$/)
  await confirmed(page, `${name} renamed deleted`)
  await page.getByRole('textbox', { name: 'Filter by name or type' }).fill(name)
  await expect(page.getByText('No middleware matches that filter.')).toBeVisible()
})

test('a bad configuration is named and can be fixed and sent again', async ({ page }) => {
  const name = unique('E2E headers')
  await open(page, '/middlewares/new', 'New middleware')
  const form = page.getByRole('form', { name: 'New middleware' })
  await form.getByRole('textbox', { name: 'Name' }).fill(name)
  await choose(form, page, 'Type', 'Headers')
  await form.getByRole('textbox', { name: 'Configuration' }).fill('{ not json')
  await form.getByRole('button', { name: 'Create middleware' }).click()
  await expect(form.getByText(/This is not valid JSON/)).toBeVisible()

  await form.getByRole('textbox', { name: 'Configuration' }).fill('{"customResponseHeaders": {"X-E2E": "yes"}}')
  await form.getByRole('button', { name: 'Create middleware' }).click()
  await expect(page.getByRole('heading', { level: 1, name })).toBeVisible()

  await page.getByRole('button', { name: 'Delete' }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Delete middleware' }).click()
  await expect(page).toHaveURL(/\/middlewares$/)
})

test('every type of middleware lays out its form in line', async ({ page }) => {
  // One accessibility scan for each type, so this needs more than the usual time.
  test.setTimeout(120_000)
  await open(page, '/middlewares/new', 'New middleware')
  const form = page.getByRole('form', { name: 'New middleware' })
  for (const type of Object.values(MIDDLEWARE_TYPES)) {
    await choose(form, page, 'Type', type.label)
    await expect(page.getByRole('listbox')).toBeHidden()
    await checkScreen(page)
  }
})
