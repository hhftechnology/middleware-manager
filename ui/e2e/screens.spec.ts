import { checkScreen, open, resourceId, test } from './fixtures'
import { RESOURCE_TABS, SCREENS } from './screens'

for (const screen of SCREENS) {
  test(`${screen.path} loads and meets WCAG AA`, async ({ page }) => {
    await open(page, screen.path, screen.title)
    await checkScreen(page)
  })
}

for (const tab of RESOURCE_TABS) {
  test(`the resource ${tab} tab loads and meets WCAG AA`, async ({ page }) => {
    const id = await resourceId(page, 'app.example.com')
    await open(page, `/resources/${id}/${tab}`, 'app.example.com')
    await checkScreen(page)
  })
}
