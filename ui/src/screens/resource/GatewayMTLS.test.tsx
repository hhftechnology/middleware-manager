import { screen } from '@testing-library/react'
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
  expect(await screen.findByText(/mm-mtls-verify@http/)).toBeInTheDocument()
  expect(screen.getByText(/app1-router-mtlsauth@http/)).toBeInTheDocument()
})
