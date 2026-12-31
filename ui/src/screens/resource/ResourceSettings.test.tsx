import { screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { makeResource, makeService } from '@/test/fixtures'
import { secureHeaders } from '@/test/api'
import { findTitle, renderApp } from '@/test/render'

const assigned = {
  resource_id: 'app1-router',
  service: { id: 'svc-1', name: 'backend', type: 'loadBalancer', config: {} },
}

describe('Resource service', () => {
  const PATH = '/resources/app1-router/service'

  it("starts on Pangolin's service and moves traffic to one made here", async () => {
    const { user, server } = renderApp(PATH, {
      'POST /api/resources/app1-router/service': { body: { message: 'Assigned' } },
    })
    expect(await screen.findByText("Pangolin's service")).toBeInTheDocument()
    expect(screen.getByText('app1-service')).toBeInTheDocument()
    const form = screen.getByRole('form', { name: 'Use another service' })
    await user.click(within(form).getByRole('combobox', { name: 'Use another service' }))
    await user.click(await screen.findByRole('option', { name: 'backend' }))
    server.set('GET /api/resources/app1-router/service', { body: assigned })
    await user.click(within(form).getByRole('button', { name: 'Use this service' }))
    expect(await screen.findByText('Traffic now goes to backend')).toBeInTheDocument()
    expect(server.writes()).toEqual([
      { method: 'POST', path: '/api/resources/app1-router/service', body: { service_id: 'svc-1' } },
    ])
    expect(await screen.findByRole('link', { name: 'Edit it' })).toHaveAttribute('href', '/services/svc-1')
    expect(screen.getByRole('link', { name: 'create a service' })).toHaveAttribute('href', '/services/new')
  })

  it("goes back to Pangolin's service", async () => {
    const { user, server } = renderApp(PATH, {
      'GET /api/resources/app1-router/service': { body: assigned },
      'DELETE /api/resources/app1-router/service': { body: {} },
      'GET /api/services': { body: [makeService(), makeService({ id: 'svc-2', name: 'other' })] },
    })
    await user.click(await screen.findByRole('button', { name: "Use Pangolin's service" }))
    expect(await screen.findByText("Back to Pangolin's service")).toBeInTheDocument()
    expect(server.writes()).toEqual([{ method: 'DELETE', path: '/api/resources/app1-router/service', body: undefined }])
  })

  it('offers no change on a disabled resource', async () => {
    renderApp(PATH, { 'GET /api/resources/app1-router': { body: makeResource({ status: 'disabled' }) } })
    expect(await screen.findByText("Pangolin's service")).toBeInTheDocument()
    expect(screen.queryByRole('form', { name: 'Use another service' })).not.toBeInTheDocument()
  })
})

describe('Resource router', () => {
  const PATH = '/resources/app1-router/router'

  it("shows Pangolin's entry points and certificate names as they are", async () => {
    renderApp(PATH, {
      'GET /api/resources/app1-router': { body: makeResource({ entrypoints: 'web,websecure', tls_domains: '' }) },
    })
    expect(await screen.findByText('web, websecure')).toBeInTheDocument()
    expect(screen.getByText('None')).toBeInTheDocument()
  })

  it('saves the router priority', async () => {
    const { user, server } = renderApp(PATH, {
      'PUT /api/resources/app1-router/config/priority': { body: {} },
    })
    const form = await screen.findByRole('form', { name: 'Router priority' })
    const input = within(form).getByRole('textbox', { name: 'Router priority' })
    expect(input).toHaveValue('100')
    await user.clear(input)
    await user.type(input, '300')
    await user.click(within(form).getByRole('button', { name: 'Save priority' }))
    expect(await screen.findByText('Router priority saved')).toBeInTheDocument()
    expect(server.writes()).toEqual([
      { method: 'PUT', path: '/api/resources/app1-router/config/priority', body: { router_priority: 300 } },
    ])
  })

  it('saves request headers and points at a line that is not a header', async () => {
    const { user, server } = renderApp(PATH, {
      'PUT /api/resources/app1-router/config/headers': { body: {} },
    })
    const form = await screen.findByRole('form', { name: 'Request headers' })
    const box = within(form).getByRole('textbox', { name: 'Headers to add' })
    await user.type(box, 'X-Forwarded-Host: app1.example.test{Enter}not a header')
    await user.click(within(form).getByRole('button', { name: 'Save headers' }))
    expect(await within(form).findByText('Line 2 is not a header. Write it as Name: value.')).toBeInTheDocument()
    expect(server.writes()).toEqual([])
    await user.clear(box)
    await user.type(box, 'X-Forwarded-Host: app1.example.test')
    await user.click(within(form).getByRole('button', { name: 'Save headers' }))
    expect(await screen.findByText('Request headers saved')).toBeInTheDocument()
    expect(server.writes()).toEqual([
      {
        method: 'PUT',
        path: '/api/resources/app1-router/config/headers',
        body: { custom_headers: { 'X-Forwarded-Host': 'app1.example.test' } },
      },
    ])
  })

  it('locks both forms on a disabled resource', async () => {
    renderApp(PATH, { 'GET /api/resources/app1-router': { body: makeResource({ status: 'disabled' }) } })
    expect(await screen.findByRole('button', { name: 'Save priority' })).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Save headers' })).toBeDisabled()
  })
})

describe('Resource security', () => {
  const PATH = '/resources/app1-router/security'
  const readyMTLS = {
    'GET /api/mtls/config': {
      body: { enabled: true, ca_subject: 'CN=MM', certs_base_path: '/certs', has_ca: true, client_count: 1 },
    },
  }

  it('turns secure headers on and says why mutual TLS is locked', async () => {
    const { user, server } = renderApp(PATH, {
      'PUT /api/resources/app1-router/config/secure-headers': { body: {} },
    })
    await findTitle('app1.example.test')
    expect(await screen.findByText('Set up a certificate authority and turn mutual TLS on first.')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Turn on Mutual TLS' })).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Turn on Secure headers' }))
    expect(await screen.findByText('Secure headers turned on')).toBeInTheDocument()
    expect(server.writes()).toEqual([
      { method: 'PUT', path: '/api/resources/app1-router/config/secure-headers', body: { enabled: true } },
    ])
  })

  it('turns TLS hardening on', async () => {
    const { user, server } = renderApp(PATH, {
      'PUT /api/resources/app1-router/config/tls-hardening': { body: {} },
    })
    await user.click(await screen.findByRole('button', { name: 'Turn on TLS hardening' }))
    expect(await screen.findByText('TLS hardening turned on')).toBeInTheDocument()
    expect(server.writes()[0]?.body).toEqual({ enabled: true })
  })

  it('needs shared secure headers before a resource can have them', async () => {
    renderApp(PATH, {
      'GET /api/security/config': {
        body: {
          tls_hardening_enabled: false,
          secure_headers_enabled: false,
          post_quantum_only: false,
          secure_headers: secureHeaders,
        },
      },
    })
    expect(await screen.findByText('Turn secure headers on for all resources first.')).toBeInTheDocument()
  })

  it('turns mutual TLS on once a certificate authority exists', async () => {
    const { user, server } = renderApp(PATH, {
      ...readyMTLS,
      'PUT /api/resources/app1-router/config/mtls': { body: {} },
    })
    await user.click(await screen.findByRole('button', { name: 'Turn on Mutual TLS' }))
    expect(await screen.findByText('Mutual TLS turned on')).toBeInTheDocument()
    expect(server.writes()[0]).toEqual({
      method: 'PUT',
      path: '/api/resources/app1-router/config/mtls',
      body: { mtls_enabled: true },
    })
  })

  const coveredByPangolin = {
    'GET /api/traefik-config/status': {
      body: { status: 'ok', message: '', warnings: [], pangolin_mtls: ['app1-router'] },
    },
  }

  it("locks the TLS rows before anything is tried when Pangolin's own mutual TLS covers the resource", async () => {
    renderApp(PATH, { ...readyMTLS, ...coveredByPangolin })
    expect(await screen.findByText("Pangolin's own mutual TLS covers this resource")).toBeInTheDocument()
    expect(screen.getAllByText('Pangolin sets this for the resource.')).toHaveLength(2)
    expect(screen.queryByRole('button', { name: 'Turn on Mutual TLS' })).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Turn on TLS hardening' })).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Turn on Secure headers' })).toBeInTheDocument()
  })

  it("lets a setting Pangolin's mutual TLS overrules be turned off, and never shows its rules", async () => {
    const { user, server } = renderApp(PATH, {
      ...readyMTLS,
      ...coveredByPangolin,
      'GET /api/resources/app1-router': { body: makeResource({ mtls_enabled: true }) },
      'PUT /api/resources/app1-router/config/mtls': { body: {} },
    })
    expect(await screen.findByText('Not applied while Pangolin covers the resource.')).toBeInTheDocument()
    expect(screen.queryByRole('form', { name: 'Certificate rules' })).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Turn off Mutual TLS' }))
    expect(await screen.findByText('Mutual TLS turned off')).toBeInTheDocument()
    expect(server.writes()).toEqual([
      { method: 'PUT', path: '/api/resources/app1-router/config/mtls', body: { mtls_enabled: false } },
    ])
  })

  it('keeps invalid certificate policy values on the form without saving', async () => {
    const { user, server } = renderApp(PATH, {
      ...readyMTLS,
      'GET /api/resources/app1-router': { body: makeResource({ mtls_enabled: true }) },
    })
    const form = await screen.findByRole('form', { name: 'Certificate rules' })
    await user.click(within(form).getByRole('textbox', { name: 'Rules' }))
    await user.paste('[{"type":"anyOf","rules":[{"type":"header","headers":{}}]}]')
    await user.type(within(form).getByRole('textbox', { name: 'Refresh interval' }), 'abc')
    await user.click(within(form).getByRole('textbox', { name: 'External data' }))
    await user.paste('{"url":"http://policy.example.org"}')
    await user.click(within(form).getByRole('button', { name: 'Save rules' }))
    expect(await within(form).findByText(/at least one header/i)).toBeInTheDocument()
    expect(within(form).getByText(/positive duration/i)).toBeInTheDocument()
    expect(within(form).getByText(/https url/i)).toBeInTheDocument()
    expect(server.writes()).toEqual([])
  })

  it('saves certificate rules and checks every field first', async () => {
    const { user, server } = renderApp(PATH, {
      ...readyMTLS,
      'GET /api/resources/app1-router': { body: makeResource({ mtls_enabled: true, mtls_reject_code: 0 }) },
      'PUT /api/resources/app1-router/config/mtlswhitelist': { body: {} },
    })
    const form = await screen.findByRole('form', { name: 'Certificate rules' })
    expect(screen.getByText('Mutual TLS already includes TLS hardening.')).toBeInTheDocument()
    const rules = within(form).getByRole('textbox', { name: 'Rules' })
    await user.click(rules)
    await user.paste('{"type": "allowAll"}')
    await user.click(within(form).getByRole('textbox', { name: 'External data' }))
    await user.paste('[1]')
    await user.click(within(form).getByRole('button', { name: 'Save rules' }))
    expect(await within(form).findByText('The rules must be a JSON list, written between [ and ].')).toBeInTheDocument()
    expect(
      within(form).getByText('The configuration must be a JSON object, written between { and }.'),
    ).toBeInTheDocument()
    expect(server.writes()).toEqual([])

    await user.clear(rules)
    await user.paste('[{"type": "ipRange","ranges":["192.0.2.0/24"]}]')
    await user.clear(within(form).getByRole('textbox', { name: 'External data' }))
    await user.type(within(form).getByRole('textbox', { name: 'Message when refused' }), 'No certificate')
    await user.click(within(form).getByRole('button', { name: 'Save rules' }))
    expect(await screen.findByText('Certificate rules saved')).toBeInTheDocument()
    expect(server.writes()).toEqual([
      {
        method: 'PUT',
        path: '/api/resources/app1-router/config/mtlswhitelist',
        body: {
          rules: [{ type: 'ipRange', ranges: ['192.0.2.0/24'] }],
          request_headers: {},
          reject_message: 'No certificate',
          reject_code: 403,
          refresh_interval: '',
          external_data: {},
        },
      },
    ])
  })

  it('says what to change in Traefik when mutual TLS is refused, and stays off', async () => {
    const message = 'router b@file shares app1.example.test and must also use mm-mtls-verify@http with its own mTLS middleware first'
    const { user } = renderApp(PATH, {
      ...readyMTLS,
      'PUT /api/resources/app1-router/config/mtls': { status: 409, body: { message } },
    })
    await user.click(await screen.findByRole('button', { name: 'Turn on Mutual TLS' }))
    expect(await screen.findByText(message)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Turn on Mutual TLS' })).toBeEnabled()
    expect(screen.queryByText('Mutual TLS turned on')).not.toBeInTheDocument()
  })

  it('keeps what was typed when the server refuses the certificate rules', async () => {
    const rules = '[{"type":"ipRange","ranges":["10.0.0.0/99"]}]'
    const { user } = renderApp(PATH, {
      ...readyMTLS,
      'GET /api/resources/app1-router': { body: makeResource({ mtls_enabled: true }) },
      'PUT /api/resources/app1-router/config/mtlswhitelist': { status: 400, body: { message: '10.0.0.0/99 is not a network.' } },
    })
    const form = await screen.findByRole('form', { name: 'Certificate rules' })
    await user.click(within(form).getByRole('textbox', { name: 'Rules' }))
    await user.paste(rules)
    await user.click(within(form).getByRole('button', { name: 'Save rules' }))
    expect(await screen.findByText('10.0.0.0/99 is not a network.')).toBeInTheDocument()
    expect(within(form).getByRole('textbox', { name: 'Rules' })).toHaveValue(rules)
    expect(screen.queryByText('Certificate rules saved')).not.toBeInTheDocument()
  })

  it('turns mutual TLS off for a resource that has it', async () => {
    const { user, server } = renderApp(PATH, {
      'GET /api/resources/app1-router': { body: makeResource({ mtls_enabled: true }) },
      'PUT /api/resources/app1-router/config/mtls': { status: 500, body: { message: 'Could not write the config' } },
    })
    await user.click(await screen.findByRole('button', { name: 'Turn off Mutual TLS' }))
    expect(await screen.findByText('Could not write the config')).toBeInTheDocument()
    expect(server.writes()[0]?.body).toEqual({ mtls_enabled: false })
  })

  it('says how to unlock a disabled resource', async () => {
    renderApp(PATH, { 'GET /api/resources/app1-router': { body: makeResource({ status: 'disabled' }) } })
    expect(await screen.findAllByText('Turn the resource back on in Pangolin to change this.')).toHaveLength(3)
  })
})
