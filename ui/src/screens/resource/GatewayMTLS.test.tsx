import { screen, waitFor } from '@testing-library/react'
import { expect, it } from 'vitest'

import { makeResource } from '@/test/fixtures'
import { renderApp } from '@/test/render'

const path = '/resources/app1-router/security'
const endpoint = '/api/browser-gateways/18/mtls'
const resource = makeResource({
  group_kind: 'browser_gateway',
  group_key: 'pangolin:browser-gateway:18',
  group_role: 'ui',
  pangolin_router_id: 'bg-r18-ui-router-auth',
})
const preview = {
  gateway_id: 18,
  revision: 'rev18',
  dry_run: true,
  changed: [
    { resource_id: resource.id, router: resource.pangolin_router_id, role: 'ui', status: 'active' },
    { resource_id: 'assets', router: 'bg-r18-assets-router-auth', role: 'assets', status: 'active' },
    { resource_id: 'session', router: 'bg-r18-vnc-router-auth', role: 'vnc', status: 'active' },
    { resource_id: 'down', router: 'bg-r18-maintenance-router-auth', role: 'maintenance', status: 'disabled' },
  ],
  skipped: [],
}
const routes = {
  'GET /api/resources/app1-router': { body: resource },
  'GET /api/mtls/config': {
    body: { enabled: true, ca_subject: 'CN=MM', certs_base_path: '/certs', has_ca: true, client_count: 1 },
  },
  [`PUT ${endpoint}?dry_run=true`]: { body: preview },
  [`PUT ${endpoint}`]: { body: { ...preview, dry_run: false } },
}

it('previews active and returning routers before applying mutual TLS to the whole gateway', async () => {
  const { server, user } = renderApp(path, routes)
  expect(await screen.findByText(/Gateway page, VNC connection and Page assets/)).toBeInTheDocument()
  expect(screen.getByText(/Maintenance page/)).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Turn on Mutual TLS' })).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Turn on Gateway mutual TLS' }))
  expect(await screen.findByText('Gateway mutual TLS turned on')).toBeInTheDocument()
  expect(server.writes().filter((write) => !write.path.includes('?dry_run'))).toEqual([
    { method: 'PUT', path: endpoint, body: { mtls_enabled: true, revision: 'rev18' } },
  ])
})

it('never offers to enable gateway mutual TLS without a current preview', async () => {
  renderApp(path, { ...routes, [`PUT ${endpoint}?dry_run=true`]: { status: 409, body: { message: 'Gateway changed' } } })
  expect(await screen.findByText('Gateway changed')).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: /Turn on .*mutual TLS/i })).not.toBeInTheDocument()
})

it('names the original Traefik router references for standalone mutual TLS', async () => {
  renderApp(path, { 'GET /api/resources/app1-router': { body: makeResource({ source_type: 'traefik' }) } })
  // People copy these into Traefik, so each stands alone in the design system's code style.
  expect(await screen.findByText('mm-mtls-verify@http', { selector: 'code' })).toBeInTheDocument()
  expect(screen.getByText('app1-router-mtlsauth@http', { selector: 'code' })).toBeInTheDocument()
})

it('turns the whole gateway off with the revision it previewed', async () => {
  const { server, user } = renderApp(path, {
    ...routes,
    'GET /api/resources/app1-router': { body: { ...resource, mtls_enabled: true } },
  })
  await user.click(await screen.findByRole('button', { name: 'Turn off Gateway mutual TLS' }))
  expect(await screen.findByText('Gateway mutual TLS turned off')).toBeInTheDocument()
  expect(server.writes().slice(0, 2)).toEqual([
    { method: 'PUT', path: `${endpoint}?dry_run=true`, body: { mtls_enabled: false } },
    { method: 'PUT', path: endpoint, body: { mtls_enabled: false, revision: 'rev18' } },
  ])
})

it('previews again when the gateway changed, and sends the new revision next', async () => {
  const { server, user } = renderApp(path, {
    ...routes,
    [`PUT ${endpoint}`]: { status: 409, body: { message: 'The gateway changed. Review the current routers and try again.' } },
  })
  const turnOn = await screen.findByRole('button', { name: 'Turn on Gateway mutual TLS' })
  server.set(`PUT ${endpoint}?dry_run=true`, { body: { ...preview, revision: 'rev19' } })
  await user.click(turnOn)
  expect(await screen.findByText('The gateway changed. Review the current routers and try again.')).toBeInTheDocument()
  server.set(`PUT ${endpoint}`, { body: { ...preview, dry_run: false } })
  await waitFor(() => expect(screen.getByRole('button', { name: 'Turn on Gateway mutual TLS' })).toBeEnabled())
  await user.click(screen.getByRole('button', { name: 'Turn on Gateway mutual TLS' }))
  expect(await screen.findByText('Gateway mutual TLS turned on')).toBeInTheDocument()
  const applied = server.writes().filter((write) => write.path === endpoint)
  expect(applied.map((write) => write.body)).toEqual([
    { mtls_enabled: true, revision: 'rev18' },
    { mtls_enabled: true, revision: 'rev19' },
  ])
})

it('offers no change on the preview of another gateway', async () => {
  renderApp(path, { ...routes, [`PUT ${endpoint}?dry_run=true`]: { body: { ...preview, gateway_id: 17 } } })
  expect(await screen.findByText('Router coverage unavailable.')).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: /Gateway mutual TLS/ })).not.toBeInTheDocument()
})

it('says why a locked gateway cannot change, and asks the server nothing', async () => {
  const { server } = renderApp(path, {
    ...routes,
    'GET /api/mtls/config': {
      body: { enabled: false, ca_subject: '', certs_base_path: '/certs', has_ca: false, client_count: 0 },
    },
  })
  expect(await screen.findByText('Set up a certificate authority and turn mutual TLS on first.')).toBeInTheDocument()
  expect(screen.queryByRole('button', { name: /Gateway mutual TLS/ })).not.toBeInTheDocument()
  expect(server.writes()).toEqual([])
})
