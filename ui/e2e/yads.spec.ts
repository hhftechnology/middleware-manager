/// <reference lib="dom" />
import type { Page } from '@playwright/test'

import { expect, open, resourceId, test } from './fixtures'
import { RESOURCE_TABS, SCREENS } from './screens'

/**
 * The Yads guide (https://yet-ds.com) as the browser paints it, on every
 * screen at the two widths the guide asks to look at. Contrast and lined-up
 * fields are in checkScreen, and what a source file can show is in
 * scripts/yads-rules.mjs.
 */
const WIDTHS = [1440, 390]

/** Settled: data in, and no placeholder left. */
async function openSettled(page: Page, path: string, title: string | RegExp) {
  await open(page, path, title)
  await expect(page.locator('output[aria-label^="Loading"]')).toHaveCount(0)
  await page.evaluate(() => document.fonts.ready)
}

/** Everything on the page as it stands that breaks the guide, in words. */
async function paintedProblems(page: Page) {
  return page.evaluate(() => {
    const found: [message: string, at?: Element][] = []
    const shown = [...document.querySelectorAll('body *')].filter((el) =>
      el.checkVisibility({ visibilityProperty: true, opacityProperty: true }),
    )

    for (const el of shown) {
      const words = [...el.childNodes].some((node) => node.nodeType === Node.TEXT_NODE && node.textContent?.trim())
      if (!words || el.closest('svg')) continue
      const style = getComputedStyle(el)
      const face = style.fontFamily.split(',')[0].replaceAll('"', '').trim()
      if (!(el.closest('code, pre') ? ['Geist Mono'] : ['Inter', 'Geist Mono']).includes(face)) found.push([`font ${face}`, el])
      if (!['400', '600', '700'].includes(style.fontWeight)) found.push([`weight ${style.fontWeight}`, el])
      if (style.textTransform !== 'none') found.push([`${style.textTransform} text`, el])
    }
    // document.fonts.check answers yes for a font nobody declared, so look for the loaded face.
    const loaded = [...document.fonts].filter((face) => face.status === 'loaded').map((face) => face.family)
    if (!loaded.some((family) => family.includes('Inter'))) found.push(['Inter is not loaded'])
    if (shown.some((el) => el.matches('code, pre, .font-mono')) && !loaded.some((family) => family.includes('Geist Mono'))) {
      found.push(['Geist Mono is not loaded'])
    }

    const primary = shown.filter((el) => el.matches('main .bg-action-primary-background'))
    if (primary.length > 1) found.push([`${primary.length} primary buttons: ${primary.map((el) => el.textContent).join(', ')}`])

    let above = 0
    for (const heading of shown.filter((el) => el.matches('h1, h2, h3, h4, h5, h6'))) {
      const level = Number(heading.tagName[1])
      if (level > above + 1) found.push([`heading level ${level} after ${above}`, heading])
      above = level
    }

    for (const region of [document.documentElement, ...document.querySelectorAll('main')]) {
      if (region.scrollWidth > region.clientWidth + 1) {
        found.push([`<${region.tagName.toLowerCase()}> scrolls sideways, ${region.scrollWidth} in ${region.clientWidth}`])
      }
    }
    // A row that overflows to the left hides its first control without making the page scroll.
    const frame = document.querySelector('main')?.getBoundingClientRect()
    for (const el of shown.filter((control) => control.matches('main :is(a, button, input, textarea):not([aria-hidden="true"])'))) {
      let holder = el.parentElement
      while (holder && holder.tagName !== 'MAIN' && !['auto', 'scroll'].includes(getComputedStyle(holder).overflowX)) holder = holder.parentElement
      const box = el.getBoundingClientRect()
      if (frame && holder?.tagName === 'MAIN' && box.width > 0 && (box.left < frame.left || box.right > frame.right)) found.push(['cut off at the edge', el])
    }
    return found.map(([message, at]) => (at ? `${message}: <${at.tagName.toLowerCase()}> ${at.textContent?.trim().slice(0, 40)}` : message))
  })
}

/** Each control the keyboard reaches that shows no Yads focus ring. */
async function ringless(page: Page) {
  // Focus set by script counts as keyboard focus once a key was the last input.
  await page.keyboard.press('Tab')
  return page.evaluate(async () => {
    const probe = document.body.appendChild(document.createElement('i'))
    probe.style.color = 'var(--color-focus-focus-outer-border)'
    const colour = getComputedStyle(probe).color
    probe.remove()
    const ringed = (el: Element | null) => !!el && getComputedStyle(el).boxShadow.includes(colour)
    const found = new Set<string>()
    const controls = document.querySelectorAll<HTMLElement>(
      'a[href], button:not(:disabled), input:not(:disabled), textarea:not(:disabled), [role="combobox"], [role="tab"]',
    )
    for (const el of controls) {
      if (!el.checkVisibility({ visibilityProperty: true }) || el.closest('[aria-hidden="true"], [inert]')) continue
      if (el.tabIndex < 0) continue
      el.focus()
      if (document.activeElement !== el) continue
      // Some controls fade their ring in.
      await Promise.all(el.getAnimations().map((animation) => animation.finished))
      let holder: Element | null = el
      let ring = [...el.children].some(ringed)
      for (let up = 0; holder && up < 4 && !ring; up++, holder = holder.parentElement) ring = ringed(holder)
      if (!ring) found.add(`<${el.tagName.toLowerCase()}> ${el.getAttribute('aria-label') ?? el.textContent?.trim() ?? ''}`)
    }
    return [...found]
  })
}

async function checkYads(page: Page, path: string, title: string | RegExp) {
  for (const width of WIDTHS) {
    await page.setViewportSize({ width, height: 900 })
    await openSettled(page, path, title)
    expect.soft(await paintedProblems(page), `at ${width}`).toEqual([])
    expect.soft(await ringless(page), `controls without the focus ring at ${width}`).toEqual([])
  }
}

for (const screen of SCREENS) {
  test(`${screen.path} follows Yads`, async ({ page }) => {
    await checkYads(page, screen.path, screen.title)
  })
}

for (const tab of RESOURCE_TABS) {
  test(`the resource ${tab} tab follows Yads`, async ({ page }) => {
    await checkYads(page, `/resources/${await resourceId(page, 'app.example.com')}/${tab}`, 'app.example.com')
  })
}

test('the fonts come from this server, and nothing else is fetched from outside', async ({ page, baseURL }) => {
  const requests: string[] = []
  page.on('request', (request) => requests.push(request.url()))
  await openSettled(page, '/', 'Dashboard')
  expect(requests.filter((url) => /\.woff2?(\?|$)/.test(url)).length).toBeGreaterThan(0)
  expect(requests.filter((url) => !url.startsWith(`${baseURL}/`) && !url.startsWith('data:'))).toEqual([])
})

test('reduced motion leaves no movement longer than a millisecond', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await openSettled(page, '/resources', 'Resources')
  const moving = await page.evaluate(() =>
    [...document.querySelectorAll('*')].flatMap((el) => {
      const { transitionDuration, animationDuration, animationName } = getComputedStyle(el)
      const times = [...transitionDuration.split(','), ...(animationName === 'none' ? [] : animationDuration.split(','))]
      return times.some((time) => parseFloat(time) > 0.001) ? [`<${el.tagName.toLowerCase()}> ${times.join(' ')}`] : []
    }),
  )
  expect(moving).toEqual([])
})

/** The guide's uneven cases: nothing, one, and a name far longer than its column. */
const LONG = `a-name-nobody-planned-for-${'x'.repeat(80)}`
const LISTS = [
  { path: '/resources', title: 'Resources', api: '**/api/resources?*', field: 'host', empty: 'Pangolin has no resources here yet.' },
  { path: '/middlewares', title: 'Middlewares', api: '**/api/middlewares', field: 'name', empty: 'No middlewares yet. Make one to get started.' },
  { path: '/services', title: 'Services', api: '**/api/services', field: 'name', empty: 'No services yet. Make one to send traffic your own way.' },
]

for (const list of LISTS) {
  test(`${list.title} reads well empty, and with one very long name`, async ({ page }) => {
    let rows: 'none' | 'one' = 'none'
    await page.route(list.api, async (route) => {
      const real = (await (await route.fetch()).json()) as Record<string, unknown>[] | null
      const one = (real ?? []).slice(0, 1).map((item) => ({ ...item, [list.field]: LONG }))
      await route.fulfill({ json: rows === 'none' ? [] : one })
    })
    for (const width of WIDTHS) {
      await page.setViewportSize({ width, height: 900 })
      rows = 'none'
      await openSettled(page, list.path, list.title)
      await expect(page.getByText(list.empty)).toBeVisible()
      expect(await paintedProblems(page), `empty at ${width}`).toEqual([])

      rows = 'one'
      await openSettled(page, list.path, list.title)
      const link = page.getByRole('table', { name: list.title }).getByRole('link', { name: LONG })
      await expect(link).toBeVisible()
      expect(await paintedProblems(page), `one long name at ${width}`).toEqual([])
      const cells = page.getByRole('table', { name: list.title }).locator('td')
      expect(
        await cells.evaluateAll((all) => all.filter((cell) => cell.scrollWidth > cell.clientWidth + 1).map((cell) => cell.textContent)),
        `cells spilling at ${width}`,
      ).toEqual([])
    }
  })
}
