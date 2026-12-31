import { AxeBuilder } from '@axe-core/playwright'
import { expect, test as base, type ConsoleMessage, type Locator, type Page } from '@playwright/test'

interface FailedLoad {
  status: number
  url: RegExp
}

/**
 * Answers the API gives on purpose that the browser still logs as a failed
 * load. A resource with no service of its own answers 404 on its service,
 * which the Service tab shows as using Pangolin's.
 */
const ALWAYS_EXPECTED: FailedLoad[] = [{ status: 404, url: /\/api\/resources\/[^/]+\/service$/ }]

const expectedByPage = new WeakMap<Page, FailedLoad[]>()

/** Tells the page fixture that a test sends a change the server refuses on purpose. */
export function expectRefusal(page: Page, status: number, url: RegExp) {
  expectedByPage.set(page, [...(expectedByPage.get(page) ?? []), { status, url }])
}

function expected(page: Page, message: ConsoleMessage) {
  const url = message.location().url
  return [...ALWAYS_EXPECTED, ...(expectedByPage.get(page) ?? [])].some(
    (load) => message.text().includes(String(load.status)) && load.url.test(url),
  )
}

/**
 * Every browser test gets a page that fails the test on any console error or
 * uncaught exception, so a screen that throws cannot pass by looking right.
 */
export const test = base.extend<{ page: Page }>({
  page: async ({ page }, provide) => {
    const problems: string[] = []
    page.on('console', (message) => {
      if (message.type() === 'error' && !expected(page, message)) problems.push(`${message.text()} ${message.location().url}`)
    })
    page.on('pageerror', (error) => problems.push(error.message))
    await provide(page)
    expect(problems, 'the page logged errors').toEqual([])
  },
})

export { expect }

/** The WCAG 2.2 A and AA rules, colour contrast among them. */
const WCAG_TAGS = ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa']

/** Fails with each WCAG rule broken and where, so a report names the element. */
async function expectAccessible(page: Page) {
  const { violations } = await new AxeBuilder({ page }).withTags(WCAG_TAGS).analyze()
  const found = violations.flatMap((rule) =>
    rule.nodes.map((node) => `${rule.id}: ${node.target.join(' ')} (${node.failureSummary ?? ''})`),
  )
  expect(found, 'axe found WCAG problems').toEqual([])
}

/** Where an element starts on the page, to the nearest pixel. */
async function top(locator: Locator) {
  return Math.round((await locator.boundingBox())?.y ?? -1)
}

/** How far apart the highest and lowest of some positions are. */
function spread(values: number[]) {
  return Math.max(...values) - Math.min(...values)
}

/**
 * Fails for each row of fields whose labels or controls do not start on one
 * line, and each row of facts whose values do not, so a help line under one
 * label cannot push its control below its neighbour's again.
 */
async function expectAligned(page: Page) {
  const found: string[] = []
  for (const row of await page.locator('[data-slot="field-row"]').all()) {
    const fields = await row.locator(':scope > *').all()
    const starts = await Promise.all(fields.map(top))
    // Below the small breakpoint the fields stack, one to a line.
    if (fields.length < 2 || spread(starts) > 1) continue
    const name = (await fields[0].locator(':scope > *').first().textContent()) ?? 'a row'
    const labels = await Promise.all(fields.map((field) => top(field.locator(':scope > *').nth(0))))
    const controls = await Promise.all(fields.map((field) => top(field.locator(':scope > *').nth(1))))
    if (spread(labels) > 1) found.push(`labels out of line in the row starting ${name}`)
    if (spread(controls) > 1) found.push(`controls out of line in the row starting ${name}`)
  }
  for (const row of await page.locator('[data-slot="inline-fields"]').all()) {
    const fields = await row.locator(':scope > :not([data-slot="inline-fields-action"])').all()
    const starts = await Promise.all(fields.map(top))
    // Below the small breakpoint the fields and the button stack.
    if (fields.length < 1 || spread(starts) > 1) continue
    const name = (await fields[0].locator(':scope > *').first().textContent()) ?? 'a row'
    const controls = await Promise.all(fields.map((field) => top(field.locator(':scope > *').nth(1))))
    const button = await top(row.locator('[data-slot="inline-fields-action"] button').first())
    if (spread([...controls, button]) > 1) found.push(`controls and button out of line in the row starting ${name}`)
  }
  for (const list of await page.locator('[data-slot="fact-list"]').all()) {
    const byLine = new Map<number, number[]>()
    for (const fact of await list.locator(':scope > *').all()) {
      const line = await top(fact)
      byLine.set(line, [...(byLine.get(line) ?? []), await top(fact.locator('dd'))])
    }
    const name = (await list.locator('dt').first().textContent()) ?? 'a list'
    if ([...byLine.values()].some((values) => spread(values) > 1)) found.push(`values out of line in the facts starting ${name}`)
  }
  expect(found, 'fields or facts out of line').toEqual([])
}

/** Checks the screen as it stands: WCAG 2.2 AA, contrast among it, and every row of fields and facts in line. */
export async function checkScreen(page: Page) {
  await expectAccessible(page)
  await expectAligned(page)
}

/** Opens a screen and waits for its title, which shows once its data loaded. */
export async function open(page: Page, path: string, title: string | RegExp) {
  await page.goto(path)
  await expect(page.getByRole('heading', { level: 1, name: title })).toBeVisible()
}

/** The id of the resource for a host, read from the API the UI uses. */
export async function resourceId(page: Page, host: string) {
  const response = await page.request.get('/api/resources?status=all')
  const resources = (await response.json()) as { id: string; host: string }[]
  const found = resources.find((resource) => resource.host === host)
  if (!found) throw new Error(`No resource for ${host}.`)
  return found.id
}

/** A name unique to the theme the test runs in, so the two runs never collide. */
export function unique(name: string) {
  return `${name} ${test.info().project.name}`
}

/** The middlewares Traefik is handed for one router. */
export async function routerMiddlewares(page: Page, name: string) {
  const found = (await traefikRouter(page, name)).middlewares
  return Array.isArray(found) ? (found as string[]) : []
}

/** Makes a middleware through the API, for flows that need one to exist. */
export async function makeMiddleware(page: Page, name: string, type: string, config: object) {
  const response = await page.request.post('/api/middlewares', { data: { name, type, config } })
  expect(response.ok(), await response.text()).toBe(true)
  return ((await response.json()) as { id: string }).id
}

/** Picks an option in a design-system Select, found by its field label, and waits until the menu has closed. */
export async function choose(scope: Page | Locator, page: Page, label: string, option: string) {
  await scope.getByRole('combobox', { name: label, exact: true }).click()
  await page.getByRole('option', { name: option, exact: true }).click()
  await expect(page.getByRole('listbox')).toHaveCount(0)
}

/** The folder the test manager may keep certificates in, as e2e/serve.mjs sets it. */
const certsRoot = process.env.E2E_CERTS_ROOT
if (!certsRoot) throw new Error('The test configuration must supply E2E_CERTS_ROOT')
export const CERTS_FOLDER = `${certsRoot}/certs`

/** A dynamic configuration as Traefik reads it, with the sections these tests look at. */
export interface DynamicConfig {
  http: {
    routers: Record<string, Record<string, unknown>>
    middlewares?: Record<string, Record<string, unknown>>
  }
  tls?: { options?: Record<string, Record<string, unknown>> }
}

/** The manager's merged dynamic configuration, which Traefik polls. */
export async function traefikConfig(page: Page) {
  const response = await page.request.get('/api/v1/traefik-config')
  return (await response.json()) as DynamicConfig
}

/** Pangolin's own configuration, read from the test upstream the manager merges into. */
export async function pangolinConfig(page: Page) {
  const response = await page.request.get(`http://${process.env.E2E_UPSTREAM_ADDR ?? '127.0.0.1:3467'}/api/v1/traefik-config`)
  return (await response.json()) as DynamicConfig
}

/** One router as Traefik is handed it. */
export async function traefikRouter(page: Page, name: string) {
  return (await traefikConfig(page)).http.routers[name] ?? {}
}

/** Sends a change straight to the API, for setup and clean-up around a flow. */
export async function send(page: Page, method: 'PUT' | 'POST' | 'DELETE', path: string, data?: object) {
  const response = await page.request.fetch(path, { method, data })
  expect(response.ok(), `${method} ${path}: ${await response.text()}`).toBe(true)
}

/** Presses a button that asks to be sure, then the confirming one in its dialog. */
export async function pressAndConfirm(page: Page, button: string, dialog: string, action: string) {
  await page.getByRole('button', { name: button, exact: true }).click()
  await page.getByRole('alertdialog', { name: dialog }).getByRole('button', { name: action, exact: true }).click()
}

/**
 * Waits for the toast that confirms a change and dismisses it, as a person
 * would before reaching for a control the toast sits over.
 */
export async function confirmed(page: Page, title: string) {
  const toast = page.getByRole('dialog', { name: title })
  await expect(toast).toBeVisible()
  // The dismiss button is hidden from assistive tech until the stack opens,
  // which pointing at it does.
  await toast.hover()
  await toast.getByRole('button', { name: 'Dismiss' }).click()
  await expect(toast).toBeHidden()
}
