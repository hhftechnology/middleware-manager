import { screen, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import { secureHeaders } from '@/test/api'
import { findTitle, renderApp } from '@/test/render'

const withCA = {
  enabled: true,
  ca_subject: 'CN=Home Lab CA',
  certs_base_path: '/certs',
  has_ca: true,
  client_count: 2,
  ca_expiry: '2031-12-12T00:00:00Z',
}
const laptop = {
  id: 'c1',
  name: 'Laptop',
  subject: 'CN=Laptop',
  expiry: '2030-01-01T00:00:00Z',
  revoked: false,
  downloaded: false,
  created_at: '2026-12-12T00:00:00Z',
}
const oldPhone = { ...laptop, id: 'c2', name: 'Old phone', revoked: true }
const expired = { ...laptop, id: 'c3', name: 'Tablet', expiry: '2020-01-01T00:00:00Z' }
const desktop = { ...laptop, id: 'c4', name: 'Desktop', downloaded: true }

describe('Security: TLS', () => {
  it('turns post-quantum only on', async () => {
    const { user, server } = renderApp('/security/tls', {
      'PUT /api/security/post-quantum-only/enable': { body: {} },
    })
    await findTitle('Security')
    expect(screen.getByText(/offer X25519MLKEM768 first/)).toBeInTheDocument()
    await user.click(await screen.findByRole('button', { name: 'Turn on Post-quantum only' }))
    expect(await screen.findByText('Post-quantum only turned on')).toBeInTheDocument()
    expect(server.writes()).toEqual([
      { method: 'PUT', path: '/api/security/post-quantum-only/enable', body: undefined },
    ])
  })

  it('turns it back off', async () => {
    const { user, server } = renderApp('/security/tls', {
      'GET /api/security/config': {
        body: {
          tls_hardening_enabled: false,
          secure_headers_enabled: true,
          post_quantum_only: true,
          secure_headers: secureHeaders,
        },
      },
      'PUT /api/security/post-quantum-only/disable': { body: {} },
    })
    await user.click(await screen.findByRole('button', { name: 'Turn off Post-quantum only' }))
    expect(await screen.findByText('Post-quantum only turned off')).toBeInTheDocument()
    expect(server.writes()[0]?.path).toBe('/api/security/post-quantum-only/disable')
  })
})

describe('Security: secure headers', () => {
  it('turns the shared headers off and saves their values', async () => {
    const { user, server } = renderApp('/security/headers', {
      'PUT /api/security/secure-headers/disable': { body: {} },
      'PUT /api/security/secure-headers/config': { body: {} },
    })
    await user.click(await screen.findByRole('button', { name: 'Turn off Secure headers' }))
    expect(await screen.findByText('Secure headers turned off')).toBeInTheDocument()
    const form = screen.getByRole('form', { name: 'Secure header values' })
    const frame = within(form).getByRole('textbox', { name: 'X-Frame-Options' })
    expect(frame).toHaveValue('SAMEORIGIN')
    await user.clear(frame)
    await user.type(frame, 'DENY')
    await user.click(within(form).getByRole('button', { name: 'Save headers' }))
    expect(await screen.findByText('Secure headers saved')).toBeInTheDocument()
    expect(server.writes()[1]).toEqual({
      method: 'PUT',
      path: '/api/security/secure-headers/config',
      body: { ...secureHeaders, x_frame_options: 'DENY' },
    })
  })
})

describe('Security: mutual TLS', () => {
  const PATH = '/security/mtls'

  it('starts with a certificate authority and keeps the switch locked until then', async () => {
    const { user, server } = renderApp(PATH, { 'POST /api/mtls/ca': { body: {} } })
    expect(await screen.findByText('Create a certificate authority first.')).toBeInTheDocument()
    const form = screen.getByRole('form', { name: 'New certificate authority' })
    const create = within(form).getByRole('button', { name: 'Create certificate authority' })
    expect(create).toBeDisabled()
    await user.type(within(form).getByRole('textbox', { name: 'Name' }), '  Home Lab CA ')
    await user.type(within(form).getByRole('textbox', { name: 'Organization' }), 'Home')
    await user.type(within(form).getByRole('textbox', { name: 'Country code' }), 'INX')
    server.set('GET /api/mtls/config', { body: { ...withCA, enabled: false, client_count: 0 } })
    await user.click(create)
    expect(await screen.findByText('Certificate authority created')).toBeInTheDocument()
    expect(server.writes()).toEqual([
      {
        method: 'POST',
        path: '/api/mtls/ca',
        body: { common_name: 'Home Lab CA', organization: 'Home', country: 'IN', validity_days: 1825 },
      },
    ])
    expect(await screen.findByText('CN=Home Lab CA')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Turn on Mutual TLS' })).toBeInTheDocument()
  })

  it('lets the certificate folder be chosen before the authority is made', async () => {
    const { user, server } = renderApp(PATH, { 'PUT /api/mtls/config/path': { body: {} } })
    const folder = await screen.findByRole('form', { name: 'Certificate folder' })
    const path = within(folder).getByRole('textbox', { name: 'Certificate folder' })
    await user.clear(path)
    await user.type(path, '/data/certs')
    await user.click(within(folder).getByRole('button', { name: 'Save folder' }))
    expect(await screen.findByText('Certificate folder saved')).toBeInTheDocument()
    expect(server.writes()).toEqual([
      { method: 'PUT', path: '/api/mtls/config/path', body: { certs_base_path: '/data/certs' } },
    ])
    expect(screen.getByRole('form', { name: 'New certificate authority' })).toBeInTheDocument()
  })

  it("installs HHF Technology's plugin when mutual TLS has none, and says why", async () => {
    const { user, server } = renderApp(PATH, {
      'GET /api/mtls/plugin/check': {
        body: {
          installed: false,
          plugin_name: 'mtlswhitelist',
          version: '',
          status: 'missing',
          revocation_module: 'github.com/hhftechnology/mtlswhitelist',
          required_version: 'v0.5.0',
        },
      },
      'POST /api/plugins/install': { body: { message: 'added', moduleName: 'github.com/hhftechnology/mtlswhitelist' } },
    })
    expect(await screen.findByText("Install HHF Technology's mtlswhitelist plugin")).toBeInTheDocument()
    expect(screen.getByText(/refuses revoked certificates/)).toBeInTheDocument()
    expect(screen.queryByText(/smerschjohann/)).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: "Install HHF Technology's build" }))
    expect(
      await screen.findByText('github.com/hhftechnology/mtlswhitelist v0.5.0 added. Restart Traefik once to load it.'),
    ).toBeInTheDocument()
    expect(server.writes()).toEqual([
      {
        method: 'POST',
        path: '/api/plugins/install',
        body: { moduleName: 'github.com/hhftechnology/mtlswhitelist', version: 'v0.5.0' },
      },
    ])
  })

  it('asks for an update when an older release of the plugin is loaded', async () => {
    renderApp(PATH, {
      'GET /api/mtls/plugin/check': {
        body: {
          installed: true,
          plugin_name: 'mtlswhitelist',
          version: 'v0.4.0',
          module: 'github.com/hhftechnology/mtlswhitelist',
          status: 'outdated',
          revocation_module: 'github.com/hhftechnology/mtlswhitelist',
          required_version: 'v0.5.0',
          supports_revocation: false,
        },
      },
    })
    expect(await screen.findByText('Update mtlswhitelist to v0.5.0')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Update to v0.5.0' })).toBeInTheDocument()
  })

  it('lists client certificates with their state and how to get each one', async () => {
    renderApp(PATH, {
      'GET /api/mtls/config': { body: withCA },
      'GET /api/mtls/clients': { body: [laptop, oldPhone, expired, desktop] },
    })
    const table = await screen.findByRole('table', { name: 'Client certificates' })
    const row = (name: RegExp) => within(table).getByRole('row', { name })
    expect(within(row(/Laptop/)).getByText('Valid')).toBeInTheDocument()
    expect(within(row(/Laptop/)).getByRole('button', { name: 'Download Laptop' })).toBeInTheDocument()
    expect(await within(row(/Old phone/)).findByText('Revoked')).toBeInTheDocument()
    expect(within(row(/Old phone/)).queryByRole('button', { name: 'Download Old phone' })).not.toBeInTheDocument()
    expect(within(row(/Tablet/)).getByText('Expired')).toBeInTheDocument()
    expect(within(row(/Desktop/)).getByText('Downloaded')).toBeInTheDocument()
    expect(within(row(/Desktop/)).queryByRole('button', { name: 'Download Desktop' })).not.toBeInTheDocument()
    expect(screen.getByText(/2 client certificates issued/)).toBeInTheDocument()
  })

  it('ends the overlap only for the replaced authority it showed', async () => {
    const { user, server } = renderApp(PATH, {
      'GET /api/mtls/config': {
        body: {
          ...withCA,
          previous_ca_subject: 'CN=Old CA',
          previous_ca_until: '2027-01-15T00:00:00Z',
          previous_ca_fingerprint: 'ab12',
        },
      },
      'GET /api/mtls/clients': { body: [] },
      'POST /api/mtls/ca/end-overlap': { body: {} },
    })
    await user.click(await screen.findByRole('button', { name: 'Stop trusting it now' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Stop trusting the previous certificate authority?' })
    await user.click(within(dialog).getByRole('button', { name: 'Stop trusting it' }))
    expect(await screen.findByText('The previous certificate authority is no longer trusted')).toBeInTheDocument()
    expect(server.writes()).toContainEqual({
      method: 'POST',
      path: '/api/mtls/ca/end-overlap',
      body: { previous_ca_fingerprint: 'ab12' },
    })
  })

  it('downloads a bundle once, after saying it is the only download', async () => {
    const saved: string[] = []
    const click = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
      saved.push(this.download)
    })
    const create = URL.createObjectURL
    URL.createObjectURL = () => 'blob:bundle'
    const { user, server } = renderApp(PATH, {
      'GET /api/mtls/config': { body: withCA },
      'GET /api/mtls/clients': { body: [laptop] },
      'GET /api/mtls/clients/c1/download': {
        text: 'p12-bytes',
        headers: { 'Content-Type': 'application/x-pkcs12', 'Content-Disposition': 'attachment; filename="Laptop.p12"' },
      },
    })
    await user.click(await screen.findByRole('button', { name: 'Download Laptop' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Download Laptop?' })
    expect(within(dialog).getByText(/can be downloaded only once/)).toBeInTheDocument()
    server.set('GET /api/mtls/clients', { body: [{ ...laptop, downloaded: true }] })
    await user.click(within(dialog).getByRole('button', { name: 'Download bundle' }))
    expect(await screen.findByText('Laptop downloaded')).toBeInTheDocument()
    expect(saved).toEqual(['Laptop.p12'])
    expect(await screen.findByText('Downloaded')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Download Laptop' })).not.toBeInTheDocument()
    click.mockRestore()
    URL.createObjectURL = create
  })

  it('shows the server message when the bundle was already taken', async () => {
    const { user } = renderApp(PATH, {
      'GET /api/mtls/config': { body: withCA },
      'GET /api/mtls/clients': { body: [laptop] },
      'GET /api/mtls/clients/c1/download': {
        status: 409,
        body: { code: 'conflict', status: 409, message: 'This bundle was already downloaded, and it can be downloaded only once.' },
      },
    })
    await user.click(await screen.findByRole('button', { name: 'Download Laptop' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Download Laptop?' })
    await user.click(within(dialog).getByRole('button', { name: 'Download bundle' }))
    expect(await within(dialog).findByText(/already downloaded/)).toBeInTheDocument()
  })

  it('revokes and deletes a client certificate after asking', async () => {
    const { user, server } = renderApp(PATH, {
      'GET /api/mtls/config': { body: withCA },
      'GET /api/mtls/clients': { body: [laptop] },
      'PUT /api/mtls/clients/c1/revoke': { body: { supported: true, enforced: true, state: 'enforced' } },
      'DELETE /api/mtls/clients/c1': { body: {} },
    })
    await user.click(await screen.findByRole('button', { name: 'More actions for Laptop' }))
    await user.click(await screen.findByRole('menuitem', { name: 'Revoke' }))
    let dialog = await screen.findByRole('alertdialog', { name: 'Revoke Laptop?' })
    server.set('GET /api/mtls/clients', { body: [{ ...laptop, revoked: true }] })
    await user.click(within(dialog).getByRole('button', { name: 'Revoke certificate' }))
    expect(await screen.findByText('Laptop revoked')).toBeInTheDocument()
    await user.click(await screen.findByRole('button', { name: 'More actions for Laptop' }))
    await user.click(await screen.findByRole('menuitem', { name: 'Delete' }))
    dialog = await screen.findByRole('alertdialog', { name: 'Delete Laptop?' })
    server.set('GET /api/mtls/clients', { body: [] })
    await user.click(within(dialog).getByRole('button', { name: 'Delete certificate' }))
    expect(await screen.findByText('Laptop deleted')).toBeInTheDocument()
    expect(
      await screen.findByText('No client certificates yet. Make one for each person or device.'),
    ).toBeInTheDocument()
    expect(server.writes().map((call) => `${call.method} ${call.path}`)).toEqual([
      'PUT /api/mtls/clients/c1/revoke',
      'DELETE /api/mtls/clients/c1',
    ])
  })

  it('says when Traefik still accepts a revoked certificate', async () => {
    const { user, server } = renderApp(PATH, {
      'GET /api/mtls/config': { body: withCA },
      'GET /api/mtls/clients': { body: [laptop] },
      'GET /api/mtls/plugin/check': {
        body: {
          installed: true,
          plugin_name: 'mtlswhitelist',
          version: 'v0.0.4',
          module: 'github.com/smerschjohann/mtlswhitelist',
          status: 'other_build',
          revocation_module: 'github.com/hhftechnology/mtlswhitelist',
          required_version: 'v0.5.0',
          supports_revocation: false,
        },
      },
      'PUT /api/mtls/clients/c1/revoke': { body: { supported: false, enforced: false, state: 'recorded' } },
    })
    expect(await screen.findByText("Switch to HHF Technology's mtlswhitelist plugin")).toBeInTheDocument()
    expect(screen.getByRole('button', { name: "Switch to HHF Technology's build" })).toBeInTheDocument()
    await user.click(await screen.findByRole('button', { name: 'More actions for Laptop' }))
    await user.click(await screen.findByRole('menuitem', { name: 'Revoke' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Revoke Laptop?' })
    server.set('GET /api/mtls/clients', { body: [{ ...laptop, revoked: true }] })
    await user.click(within(dialog).getByRole('button', { name: 'Revoke certificate' }))
    expect(await screen.findByText('Laptop marked revoked, but Traefik still accepts it')).toBeInTheDocument()
  })

  it('says when it cannot confirm that every Traefik refuses a revoked certificate', async () => {
    const { user, server } = renderApp(PATH, {
      'GET /api/mtls/config': { body: withCA },
      'GET /api/mtls/clients': { body: [laptop] },
      'PUT /api/mtls/clients/c1/revoke': { body: { supported: false, enforced: false, state: 'pending' } },
    })
    await user.click(await screen.findByRole('button', { name: 'More actions for Laptop' }))
    await user.click(await screen.findByRole('menuitem', { name: 'Revoke' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Revoke Laptop?' })
    server.set('GET /api/mtls/clients', { body: [{ ...laptop, revoked: true }] })
    await user.click(within(dialog).getByRole('button', { name: 'Revoke certificate' }))
    expect(
      await screen.findByText('Laptop revoked. Middleware Manager cannot confirm yet that every Traefik refuses it.'),
    ).toBeInTheDocument()
  })

  it('warns when the private keys are not encrypted', async () => {
    renderApp(PATH, { 'GET /api/mtls/config': { body: { ...withCA, key_protection: 'unencrypted' } } })
    expect(await screen.findByText('The private keys are stored unencrypted')).toBeInTheDocument()
  })

  it('signs a client certificate and clears the password after', async () => {
    const { user, server } = renderApp(PATH, {
      'GET /api/mtls/config': { body: withCA },
      'POST /api/mtls/clients': { body: laptop },
    })
    const form = await screen.findByRole('form', { name: 'New client certificate' })
    const create = within(form).getByRole('button', { name: 'Create certificate' })
    await user.type(within(form).getByRole('textbox', { name: 'Name' }), 'Laptop')
    expect(create).toBeDisabled()
    const password = within(form).getByLabelText('File password')
    await user.type(password, 'correct horse')
    await user.click(within(form).getByRole('checkbox', { name: 'Older device format' }))
    await user.click(create)
    expect(await screen.findByText('Certificate for Laptop created')).toBeInTheDocument()
    expect(server.writes()).toEqual([
      {
        method: 'POST',
        path: '/api/mtls/clients',
        body: { name: 'Laptop', validity_days: 730, p12_password: 'correct horse', legacy_p12: true },
      },
    ])
    expect(password).toHaveValue('')
  })

  it('holds back a name or a password the server would refuse', async () => {
    const { user, server } = renderApp(PATH, { 'GET /api/mtls/config': { body: withCA } })
    const form = await screen.findByRole('form', { name: 'New client certificate' })
    const create = within(form).getByRole('button', { name: 'Create certificate' })
    const name = within(form).getByRole('textbox', { name: 'Name' })
    await user.type(name, 'my laptop')
    expect(await within(form).findByText('Use only letters, digits, dots, hyphens, underscores and @.')).toBeInTheDocument()
    await user.type(within(form).getByLabelText('File password'), 'short')
    expect(within(form).getByText('Use at least 12 characters.')).toBeInTheDocument()
    expect(create).toBeDisabled()
    await user.clear(name)
    await user.type(name, 'laptop')
    expect(create).toBeDisabled()
    // Six emoji are twelve UTF-16 units but six characters to the server.
    const password = within(form).getByLabelText('File password')
    await user.clear(password)
    await user.click(password)
    await user.paste('\u{1F600}'.repeat(6))
    expect(within(form).getByText('Use at least 12 characters.')).toBeInTheDocument()
    expect(create).toBeDisabled()
    expect(server.writes()).toEqual([])
  })

  it('says which folders still hold files when the authority is deleted without them', async () => {
    const warning = 'The certificate authority was deleted, but files in /data/old/ca are left; remove them by hand.'
    const { user } = renderApp(PATH, {
      'GET /api/mtls/config': { body: withCA },
      'DELETE /api/mtls/ca': { body: { message: 'deleted', warning } },
    })
    await user.click(await screen.findByRole('button', { name: 'Delete certificate authority' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Delete the certificate authority?' })
    await user.click(within(dialog).getByRole('button', { name: 'Delete certificate authority' }))
    expect(await screen.findByText(warning)).toBeInTheDocument()
  })

  it('tries the leftover files of a deleted authority again, even with no authority', async () => {
    const { user, server } = renderApp(PATH, {
      'GET /api/mtls/config': {
        body: { ...withCA, has_ca: false, client_count: 0, ca_files_left: ['/data/old'] },
      },
      'POST /api/mtls/ca/cleanup': { body: { message: 'The leftover CA files were removed' } },
    })
    expect(await screen.findByText('/data/old')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Remove leftover files' }))
    expect(await screen.findByText('The leftover CA files were removed')).toBeInTheDocument()
    expect(server.writes()).toContainEqual(
      expect.objectContaining({ method: 'POST', path: '/api/mtls/ca/cleanup' }),
    )
  })

  it('turns mutual TLS off, moves the certificate folder and deletes the authority', async () => {
    const { user, server } = renderApp(PATH, {
      'GET /api/mtls/config': { body: withCA },
      'PUT /api/mtls/disable': { body: {} },
      'PUT /api/mtls/config/path': { body: {} },
      'DELETE /api/mtls/ca': { body: {} },
    })
    await user.click(await screen.findByRole('button', { name: 'Turn off Mutual TLS' }))
    expect(await screen.findByText('Mutual TLS turned off')).toBeInTheDocument()
    const folder = screen.getByRole('form', { name: 'Certificate folder' })
    const path = within(folder).getByRole('textbox', { name: 'Certificate folder' })
    await user.clear(path)
    await user.type(path, '/data/certs ')
    await user.click(within(folder).getByRole('button', { name: 'Save folder' }))
    expect(await screen.findByText('Certificate folder saved')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Delete certificate authority' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Delete the certificate authority?' })
    await user.click(within(dialog).getByRole('button', { name: 'Delete certificate authority' }))
    expect(await screen.findByText('Certificate authority deleted')).toBeInTheDocument()
    expect(server.writes()).toEqual([
      { method: 'PUT', path: '/api/mtls/disable', body: undefined },
      { method: 'PUT', path: '/api/mtls/config/path', body: { certs_base_path: '/data/certs' } },
      { method: 'DELETE', path: '/api/mtls/ca', body: undefined },
    ])
  })

  it('rejects an empty rule group and negative default refresh without saving', async () => {
    const { user, server } = renderApp(PATH, { 'GET /api/mtls/config': { body: withCA } })
    const form = await screen.findByRole('form', { name: 'Default certificate rules' })
    await user.click(within(form).getByRole('textbox', { name: 'Rules' }))
    await user.paste('[{"type":"noneOf","rules":[]}]')
    const refresh = within(form).getByLabelText('Refresh external data every, in seconds')
    await user.clear(refresh)
    await user.type(refresh, '-1')
    await user.click(within(form).getByRole('button', { name: 'Save default rules' }))
    expect(await within(form).findByText(/at least one rule/i)).toBeInTheDocument()
    expect(within(form).getByText(/whole number of seconds/i)).toBeInTheDocument()
    expect(server.writes()).toEqual([])
  })

  // The most seconds Go's duration holds, and 0, which means never.
  it.each([
    ['0', 'Default rules saved', [0]],
    ['9223372036', 'Default rules saved', [9223372036]],
    ['9223372037', 'Enter a whole number of seconds from 0 to 9223372036.', []],
    ['1.5', 'Enter a whole number of seconds from 0 to 9223372036.', []],
  ])('answers a default refresh of %s seconds with: %s', async (typed, answer, saved) => {
    const { user, server } = renderApp(PATH, {
      'GET /api/mtls/config': { body: withCA },
      'PUT /api/mtls/middleware/config': { body: {} },
    })
    const form = await screen.findByRole('form', { name: 'Default certificate rules' })
    const refresh = within(form).getByLabelText('Refresh external data every, in seconds')
    await user.clear(refresh)
    await user.type(refresh, typed)
    await user.click(within(form).getByRole('button', { name: 'Save default rules' }))
    expect(await screen.findByText(answer)).toBeInTheDocument()
    expect(server.writes().map((write) => (write.body as { refresh_interval: number }).refresh_interval)).toEqual(saved)
  })

  it('saves the default rules and names a bad line first', async () => {
    const { user, server } = renderApp(PATH, {
      'GET /api/mtls/config': { body: withCA },
      'PUT /api/mtls/middleware/config': { body: {} },
    })
    const form = await screen.findByRole('form', { name: 'Default certificate rules' })
    const rules = within(form).getByRole('textbox', { name: 'Rules' })
    await user.click(rules)
    await user.paste('{}')
    await user.type(within(form).getByRole('textbox', { name: 'Headers to pass on' }), 'X-Cert')
    await user.click(within(form).getByRole('button', { name: 'Save default rules' }))
    expect(await within(form).findByText('The rules must be a JSON list, written between [ and ].')).toBeInTheDocument()
    expect(within(form).getByText('Line 1 is not a header. Write it as Name: value.')).toBeInTheDocument()
    await user.clear(rules)
    await user.paste('[{"type":"header","headers":{"X-A":"1"}}]')
    await user.click(within(form).getByRole('textbox', { name: 'Headers to pass on' }))
    await user.paste(': [[.Cert.Subject.CommonName]]')
    await user.click(within(form).getByRole('button', { name: 'Save default rules' }))
    expect(await screen.findByText('Default rules saved')).toBeInTheDocument()
    expect(server.writes()).toEqual([
      {
        method: 'PUT',
        path: '/api/mtls/middleware/config',
        body: {
          rules: '[{"type":"header","headers":{"X-A":"1"}}]',
          request_headers: '{"X-Cert":"[[.Cert.Subject.CommonName]]"}',
          reject_message: 'Access denied',
          refresh_interval: 300,
        },
      },
    ])
  })
})
