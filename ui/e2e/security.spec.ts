import {
  CERTS_FOLDER,
  checkScreen,
  confirmed,
  expect,
  expectRefusal,
  open,
  pangolinConfig,
  pressAndConfirm,
  resourceId,
  send,
  test,
  traefikConfig,
  traefikRouter,
  type DynamicConfig,
} from './fixtures'

/** A resource Pangolin leaves to us, and one where Pangolin runs its own mutual TLS. */
const APP = { host: 'app.example.com', router: '1-app-router' }
const VAULT = { host: 'vault.example.com', router: '5-vault-router', option: '5-vault-mtls' }

const PANGOLIN_OWNS = 'Pangolin sets this for the resource.'

/**
 * Puts every shared security setting back, so each test starts from a clean
 * manager whichever way the last one ended.
 */
test.afterEach(async ({ page }) => {
  const app = await resourceId(page, APP.host)
  for (const setting of ['mtls', 'tls-hardening', 'secure-headers']) {
    const body = setting === 'mtls' ? { mtls_enabled: false } : { enabled: false }
    await send(page, 'PUT', `/api/resources/${app}/config/${setting}`, body)
  }
  await send(page, 'PUT', '/api/browser-gateways/9/mtls', { mtls_enabled: false })
  await send(page, 'PUT', '/api/security/post-quantum-only/disable')
  await send(page, 'PUT', '/api/security/secure-headers/disable')
  await send(page, 'PUT', `/api/resources/${app}/config/mtlswhitelist`, {})
  const mtls = (await (await page.request.get('/api/mtls/config')).json()) as { enabled: boolean; has_ca: boolean }
  if (mtls.enabled) await send(page, 'PUT', '/api/mtls/disable')
  if (mtls.has_ca) {
    const clients = (await (await page.request.get('/api/mtls/clients')).json()) as { id: string }[] | null
    for (const client of clients ?? []) await send(page, 'DELETE', `/api/mtls/clients/${client.id}`)
    await send(page, 'DELETE', '/api/mtls/ca')
  }
})

function option(config: DynamicConfig, name: string) {
  return config.tls?.options?.[name]
}

/** What Traefik is handed for the vault resource, which must be Pangolin's own. */
async function vaultAsServed(page: Parameters<typeof traefikConfig>[0]) {
  const config = await traefikConfig(page)
  const router = config.http.routers[VAULT.router]
  return {
    router,
    option: option(config, VAULT.option),
    middlewares: (router.middlewares as string[]).map((name) => config.http.middlewares?.[name]),
  }
}

test('hardened TLS offers post-quantum key exchange, and post-quantum only requires it', async ({ page }) => {
  const app = await resourceId(page, APP.host)
  await open(page, `/resources/${app}/security`, APP.host)
  await page.getByRole('button', { name: 'Turn on TLS hardening' }).click()
  await confirmed(page, 'TLS hardening turned on')
  await expect.poll(async () => (await traefikRouter(page, APP.router)).tls).toMatchObject({
    certResolver: 'letsencrypt',
    options: 'mm-tls-hardened',
  })
  const hardened = option(await traefikConfig(page), 'mm-tls-hardened')
  expect(hardened).toMatchObject({ minVersion: 'VersionTLS12', sniStrict: true })
  expect(hardened).not.toHaveProperty('curvePreferences')

  await open(page, '/security/tls', 'Security')
  await page.getByRole('button', { name: 'Turn on Post-quantum only' }).click()
  await confirmed(page, 'Post-quantum only turned on')
  await expect(page.getByText('On', { exact: true })).toBeVisible()
  await expect
    .poll(async () => option(await traefikConfig(page), 'mm-tls-hardened'))
    .toMatchObject({ minVersion: 'VersionTLS13', curvePreferences: ['X25519MLKEM768'] })
  expect(option(await traefikConfig(page), 'mm-tls-hardened')).not.toHaveProperty('cipherSuites')

  // Pangolin's own mutual TLS option is left as Pangolin sent it.
  const pangolin = await pangolinConfig(page)
  expect(option(await traefikConfig(page), VAULT.option)).toEqual(option(pangolin, VAULT.option))

  await page.getByRole('button', { name: 'Turn off Post-quantum only' }).click()
  await confirmed(page, 'Post-quantum only turned off')
  await expect
    .poll(async () => option(await traefikConfig(page), 'mm-tls-hardened'))
    .not.toHaveProperty('curvePreferences')
})

test("a resource under Pangolin's mutual TLS is locked here and served exactly as Pangolin sends it", async ({
  page,
}) => {
  // Mutual TLS is set up, so only Pangolin's ownership keeps the rows locked.
  await send(page, 'PUT', '/api/mtls/config/path', { certs_base_path: CERTS_FOLDER })
  await send(page, 'POST', '/api/mtls/ca', { common_name: 'E2E CA', organization: '', country: '', validity_days: 30 })
  await send(page, 'PUT', '/api/mtls/enable')
  const vault = await resourceId(page, VAULT.host)
  await open(page, `/resources/${vault}/security`, VAULT.host)
  await expect(page.getByText("Pangolin's own mutual TLS covers this resource")).toBeVisible()
  await expect(page.getByText(PANGOLIN_OWNS)).toHaveCount(2)
  await expect(page.getByRole('button', { name: 'Turn on Mutual TLS' })).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Turn on TLS hardening' })).toHaveCount(0)
  await expect(page.getByRole('form', { name: 'Certificate rules' })).toHaveCount(0)

  const pangolin = await pangolinConfig(page)
  const want = {
    router: pangolin.http.routers[VAULT.router],
    option: option(pangolin, VAULT.option),
    middlewares: (pangolin.http.routers[VAULT.router].middlewares as string[]).map(
      (name) => pangolin.http.middlewares?.[name],
    ),
  }
  expect(await vaultAsServed(page)).toEqual(want)

  // Even a setting turned on behind the screen's back leaves it as Pangolin sent it.
  await send(page, 'PUT', `/api/resources/${vault}/config/tls-hardening`, { enabled: true })
  await page.reload()
  await expect(page.getByText('Not applied while Pangolin covers the resource.')).toBeVisible()
  expect(await vaultAsServed(page)).toEqual(want)
  await page.getByRole('button', { name: 'Turn off TLS hardening' }).click()
  await confirmed(page, 'TLS hardening turned off')
  await expect(page.getByText(PANGOLIN_OWNS)).toHaveCount(2)
})

test('secure headers wait for the shared switch, then carry the saved values', async ({ page }) => {
  const app = await resourceId(page, APP.host)
  await open(page, `/resources/${app}/security`, APP.host)
  await expect(page.getByText('Turn secure headers on for all resources first.')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Turn on Secure headers' })).toHaveCount(0)

  await open(page, '/security/headers', 'Security')
  await page.getByRole('button', { name: 'Turn on Secure headers' }).click()
  await confirmed(page, 'Secure headers turned on')
  const form = page.getByRole('form', { name: 'Secure header values' })
  await form.getByRole('textbox', { name: 'X-Frame-Options' }).fill('SAMEORIGIN')
  await form.getByRole('button', { name: 'Save headers' }).click()
  await confirmed(page, 'Secure headers saved')

  await open(page, `/resources/${app}/security`, APP.host)
  await page.getByRole('button', { name: 'Turn on Secure headers' }).click()
  await confirmed(page, 'Secure headers turned on')
  const middleware = `${app}-secureheaders`
  await expect.poll(async () => (await traefikRouter(page, APP.router)).middlewares).toContain(middleware)
  const headers = (await traefikConfig(page)).http.middlewares?.[middleware]
  expect(headers).toMatchObject({ headers: { customResponseHeaders: { 'X-Frame-Options': 'SAMEORIGIN' } } })

  await page.getByRole('button', { name: 'Turn off Secure headers' }).click()
  await confirmed(page, 'Secure headers turned off')
  await expect.poll(async () => (await traefikRouter(page, APP.router)).middlewares).not.toContain(middleware)
})

test('set up mutual TLS: authority, client certificate, default rules, a resource and its own rules', async ({
  page,
}) => {
  await open(page, '/security/mtls', 'Security')
  await expect(page.getByText('Create a certificate authority first.')).toBeVisible()
  const folder = page.getByRole('form', { name: 'Certificate folder' })
  expectRefusal(page, 400, /\/api\/mtls\/config\/path$/)
  await folder.getByRole('textbox', { name: 'Certificate folder' }).fill('/somewhere/else')
  await folder.getByRole('button', { name: 'Save folder' }).click()
  await expect(folder.getByText(/must be inside the folder MTLS_CERTS_ROOT names/)).toBeVisible()
  await folder.getByRole('textbox', { name: 'Certificate folder' }).fill(CERTS_FOLDER)
  await folder.getByRole('button', { name: 'Save folder' }).click()
  await confirmed(page, 'Certificate folder saved')
  const ca = page.getByRole('form', { name: 'New certificate authority' })
  await expect(ca.getByRole('button', { name: 'Create certificate authority' })).toBeDisabled()
  await ca.getByRole('textbox', { name: 'Name' }).fill('E2E Lab CA')
  await ca.getByRole('textbox', { name: 'Country code' }).fill('IN')
  await ca.getByRole('button', { name: 'Create certificate authority' }).click()
  await confirmed(page, 'Certificate authority created')
  await expect(page.getByText(/CN=E2E Lab CA/)).toBeVisible()
  await page.getByRole('button', { name: 'Turn on Mutual TLS' }).click()
  await confirmed(page, 'Mutual TLS turned on')

  const client = page.getByRole('form', { name: 'New client certificate' })
  await checkScreen(page)
  await client.getByRole('textbox', { name: 'Name' }).fill('Laptop')
  await client.getByLabel('File password').fill('e2e-file-password')
  await client.getByRole('button', { name: 'Create certificate' }).click()
  await confirmed(page, 'Certificate for Laptop created')
  const row = page.getByRole('table', { name: 'Client certificates' }).getByRole('row', { name: /Laptop/ })
  await expect(row.getByText('Valid')).toBeVisible()
  const download = page.waitForEvent('download')
  await pressAndConfirm(page, 'Download Laptop', 'Download Laptop?', 'Download bundle')
  expect((await download).suggestedFilename()).toBe('Laptop.p12')
  await confirmed(page, 'Laptop downloaded')
  // The bundle is handed out once: the button gives way to a mark, and the
  // server refuses a second download.
  await expect(row.getByText('Downloaded')).toBeVisible()
  await expect(row.getByRole('button', { name: 'Download Laptop' })).toHaveCount(0)
  const clients = (await (await page.request.get('/api/mtls/clients')).json()) as { id: string; name: string }[]
  const laptop = clients.find((one) => one.name === 'Laptop')
  const again = await page.request.get(`/api/mtls/clients/${laptop?.id ?? ''}/download`)
  expect(again.status()).toBe(409)

  const defaults = page.getByRole('form', { name: 'Default certificate rules' })
  await defaults.getByRole('textbox', { name: 'Rules' }).fill('{"type": "allowAll"}')
  await defaults.getByRole('button', { name: 'Save default rules' }).click()
  await expect(defaults.getByText('The rules must be a JSON list, written between [ and ].')).toBeVisible()
  const rules = [{ type: 'ipRange', ranges: ['10.0.0.0/8'] }]
  await defaults.getByRole('textbox', { name: 'Rules' }).fill(JSON.stringify(rules))
  await defaults.getByRole('textbox', { name: 'Headers to pass on' }).fill('X-Client-CN: [[.Cert.Subject.CommonName]]')
  await defaults.getByRole('textbox', { name: 'Message when refused' }).fill('Ask an admin for a certificate')
  await defaults.getByRole('button', { name: 'Save default rules' }).click()
  await confirmed(page, 'Default rules saved')

  const app = await resourceId(page, APP.host)
  await open(page, `/resources/${app}/security`, APP.host)
  await page.getByRole('button', { name: 'Turn on Mutual TLS' }).click()
  await confirmed(page, 'Mutual TLS turned on')
  await expect(page.getByText('Mutual TLS already includes TLS hardening.')).toBeVisible()
  const middleware = `${app}-mtlsauth`
  await expect.poll(async () => (await traefikRouter(page, APP.router)).tls).toMatchObject({ options: 'mm-mtls-verify' })
  const served = await traefikConfig(page)
  expect(served.http.routers[APP.router].middlewares).toContain(middleware)
  expect(served.http.middlewares?.[middleware]).toMatchObject({
    plugin: { mtlswhitelist: { rules, requestHeaders: { 'X-Client-CN': '[[.Cert.Subject.CommonName]]' } } },
  })
  expect(option(served, 'mm-mtls-verify')).toMatchObject({ clientAuth: { clientAuthType: 'VerifyClientCertIfGiven' } })

  const own = page.getByRole('form', { name: 'Certificate rules' })
  const ownRules = [{ type: 'header', headers: { 'X-Team': 'ops' } }]
  await own.getByRole('textbox', { name: 'Rules' }).fill(JSON.stringify(ownRules))
  await own.getByRole('textbox', { name: 'Message when refused' }).fill('Certificate needed')
  await own.getByRole('button', { name: 'Save rules' }).click()
  await confirmed(page, 'Certificate rules saved')
  await expect
    .poll(async () => (await traefikConfig(page)).http.middlewares?.[middleware])
    .toMatchObject({
      plugin: { mtlswhitelist: { rules: ownRules, rejectMessage: { code: 403, message: 'Certificate needed' } } },
    })

  // Emptied again, the resource goes back to the shared rules and message.
  await own.getByRole('textbox', { name: 'Rules' }).fill('')
  await own.getByRole('textbox', { name: 'Message when refused' }).fill('')
  await own.getByRole('button', { name: 'Save rules' }).click()
  await confirmed(page, 'Certificate rules saved')
  await expect
    .poll(async () => (await traefikConfig(page)).http.middlewares?.[middleware])
    .toMatchObject({
      plugin: { mtlswhitelist: { rules, rejectMessage: { code: 403, message: 'Ask an admin for a certificate' } } },
    })

  await open(page, '/security/mtls', 'Security')
  await page.getByRole('button', { name: 'More actions for Laptop' }).click()
  await page.getByRole('menuitem', { name: 'Revoke' }).click()
  await page.getByRole('alertdialog', { name: 'Revoke Laptop?' }).getByRole('button', { name: 'Revoke certificate', exact: true }).click()
  // This Traefik's static configuration does not name HHF Technology's plugin.
  await confirmed(page, 'Laptop marked revoked, but Traefik still accepts it')
  await expect(row.getByText('Revoked')).toBeVisible()
  await expect(row.getByRole('button', { name: 'Download Laptop' })).toHaveCount(0)
  await page.getByRole('button', { name: 'More actions for Laptop' }).click()
  await page.getByRole('menuitem', { name: 'Delete' }).click()
  await page.getByRole('alertdialog', { name: 'Delete Laptop?' }).getByRole('button', { name: 'Delete certificate', exact: true }).click()
  await confirmed(page, 'Laptop deleted')
  await expect(page.getByText('No client certificates yet. Make one for each person or device.')).toBeVisible()
})

/** The three routers the fake Pangolin serves for browser gateway 9. */
const GATEWAY = { host: 'ssh.example.com', routers: ['bg-r9-ui-router', 'bg-r9-assets-router', 'bg-r9-ssh-router'] }

/** Each gateway router's TLS option and whether its own policy runs first, as Traefik is handed them. */
async function gatewayAsServed(page: Parameters<typeof traefikConfig>[0]) {
  const { routers } = (await traefikConfig(page)).http
  return GATEWAY.routers.map((name) => {
    const { tls, middlewares } = routers[name] as { tls?: { options?: string }; middlewares?: string[] }
    return { name, option: tls?.options, guarded: middlewares?.[0]?.endsWith('-mtlsauth') ?? false }
  })
}

test('mutual TLS covers every router of a gateway, holds the authority in place, and comes off again', async ({ page }) => {
  await send(page, 'PUT', '/api/mtls/config/path', { certs_base_path: CERTS_FOLDER })
  await send(page, 'POST', '/api/mtls/ca', { common_name: 'Gateway CA', organization: '', country: 'IN', validity_days: 30 })
  await send(page, 'PUT', '/api/mtls/enable')

  const id = await resourceId(page, GATEWAY.host)
  await open(page, `/resources/${id}/security`, GATEWAY.host)
  await page.getByRole('button', { name: 'Turn on Gateway mutual TLS' }).click()
  await confirmed(page, 'Gateway mutual TLS turned on')
  await expect
    .poll(() => gatewayAsServed(page))
    .toEqual(GATEWAY.routers.map((name) => ({ name, option: 'mm-mtls-verify', guarded: true })))
  await checkScreen(page)

  // The authority these routers trust cannot be taken from under them.
  await open(page, '/security/mtls', 'Security')
  expectRefusal(page, 409, /\/api\/mtls\/ca$/)
  await page.getByRole('button', { name: 'Delete certificate authority', exact: true }).click()
  const dialog = page.getByRole('alertdialog', { name: 'Delete the certificate authority?' })
  await expect(dialog.getByRole('button', { name: 'Cancel' })).toBeFocused()
  await dialog.getByRole('button', { name: 'Delete certificate authority', exact: true }).click()
  await expect(dialog.getByText(/Resources still have mutual TLS enabled/)).toBeVisible()
  await dialog.getByRole('button', { name: 'Cancel' }).click()
  await expect(page.getByText(/CN=Gateway CA/)).toBeVisible()

  await open(page, `/resources/${id}/security`, GATEWAY.host)
  await page.getByRole('button', { name: 'Turn off Gateway mutual TLS' }).click()
  await confirmed(page, 'Gateway mutual TLS turned off')
  await expect
    .poll(() => gatewayAsServed(page))
    .toEqual(GATEWAY.routers.map((name) => ({ name, option: undefined, guarded: false })))
})
