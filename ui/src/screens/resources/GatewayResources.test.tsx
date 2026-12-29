import { screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import type { Resource } from '@/api/resources'
import { makeResource } from '@/test/fixtures'
import { findTitle, renderApp } from '@/test/render'

function router(gateway: number, role: string, overrides: Partial<Resource> = {}): Resource {
  return makeResource({
    id: `gw${gateway}-${role}`,
    pangolin_router_id: `bg-r${gateway}-${role}-router-auth`,
    host: `gw${gateway}.example.test`,
    group_key: `pangolin:browser-gateway:${gateway}`,
    group_kind: 'browser_gateway',
    group_role: role,
    ...overrides,
  })
}

const ssh = [
  router(17, 'ui', { middlewares: 'crowdsec:Crowdsec:200' }),
  router(17, 'assets'),
  router(17, 'ssh'),
]
const app = makeResource({ id: 'app1-router', host: 'app1.example.test' })
// Another router on the gateway's host that is not part of it.
const sameHost = makeResource({ id: 'docs-router', pangolin_router_id: '3-docs-router-auth', host: 'gw17.example.test' })
const list = [app, ...ssh, sameHost]

describe('browser gateways in the resource list', () => {
  it('shows a gateway once, says its routers differ, and opens to its routers', async () => {
    const { user } = renderApp('/resources', {
      'GET /api/resources?status=active': { body: list },
      'GET /api/resources?status=all': { body: list },
    })
    await findTitle('Resources')
    const table = await screen.findByRole('table', { name: 'Resources' })
    // Five routers, three resources: the app, the gateway, and the unrelated router on its host.
    const hostLinks = within(table)
      .getAllByRole('link')
      .map((link) => link.textContent)
    expect(hostLinks).toEqual(['app1.example.test', 'gw17.example.test', 'gw17.example.test'])
    expect(within(table).getByText('Browser gateway, SSH, 3 routers')).toBeInTheDocument()
    expect(within(table).getByText('Not on every router')).toBeInTheDocument()

    await user.click(within(table).getByRole('button', { name: 'Expand gw17.example.test' }))
    const routers = await screen.findByRole('table', { name: 'Routers of gw17.example.test' })
    expect(within(routers).getAllByRole('link').map((link) => [link.textContent, link.getAttribute('href')])).toEqual([
      ['Gateway page', '/resources/gw17-ui/middlewares'],
      ['SSH connection', '/resources/gw17-ssh/middlewares'],
      ['Page assets', '/resources/gw17-assets/middlewares'],
    ])
  })

  it('finds a gateway by one of its router names', async () => {
    const { user } = renderApp('/resources', {
      'GET /api/resources?status=active': { body: list },
      'GET /api/resources?status=all': { body: list },
    })
    const table = await screen.findByRole('table', { name: 'Resources' })
    await user.type(screen.getByRole('searchbox', { name: 'Filter by host or router' }), 'ssh-router')
    expect(within(table).getAllByRole('link').map((link) => link.textContent)).toEqual(['gw17.example.test'])
  })

  it('counts a gateway once on the dashboard', async () => {
    renderApp('/', {
      'GET /api/resources?status=active': { body: list },
      'GET /api/resources?status=all': { body: list },
    })
    const metric = await screen.findByText('Active resources')
    expect(await within(metric.closest('section, article, div') as HTMLElement).findByText('3')).toBeInTheDocument()
  })
})

describe('the gateway panel on a gateway router', () => {
  const routes = {
    'GET /api/resources?status=active': { body: list },
    'GET /api/resources?status=all': { body: list },
    'GET /api/resources/gw17-ssh': { body: ssh[2] },
    'GET /api/resources/gw17-ssh/external-middlewares': { body: [] },
    'GET /api/middlewares': {
      body: [
        { id: 'crowdsec', name: 'Crowdsec', type: 'plugin', config: {} },
        { id: 'rate-limit', name: 'Rate Limit', type: 'rateLimit', config: {} },
      ],
    },
  }

  it('lists the routers and where each middleware is missing', async () => {
    renderApp('/resources/gw17-ssh/middlewares', routes)
    const routers = await screen.findByRole('table', { name: 'Routers of this gateway' })
    expect(within(routers).getByText('(this router)')).toBeInTheDocument()
    expect(await within(routers).findByRole('link', { name: 'Gateway page' })).toHaveAttribute('href', '/resources/gw17-ui/middlewares')
    const coverage = screen.getByRole('table', { name: 'Middlewares across this gateway' })
    expect(within(coverage).getByText('1 of 3: not on SSH connection and Page assets')).toBeInTheDocument()
  })

  it('previews, then applies a middleware to every router and names the routers it changes', async () => {
    const preview = {
      gateway_id: 17,
      middleware_id: 'rate-limit',
      dry_run: true,
      changed: [
        { resource_id: 'gw17-ui', router: 'bg-r17-ui-router-auth', role: 'ui' },
        { resource_id: 'gw17-ssh', router: 'bg-r17-ssh-router-auth', role: 'ssh' },
      ],
      skipped: [{ resource_id: 'gw17-assets', router: 'bg-r17-assets-router-auth', role: 'assets', reason: 'already_assigned' }],
    }
    const { user, server } = renderApp('/resources/gw17-ssh/middlewares', {
      ...routes,
      'POST /api/browser-gateways/17/middlewares?dry_run=true': { body: preview },
      'POST /api/browser-gateways/17/middlewares': { body: { ...preview, dry_run: false } },
    })
    const form = await screen.findByRole('form', { name: 'Apply a middleware to every router of this gateway' })
    await user.click(within(form).getByRole('combobox'))
    await user.click(await screen.findByRole('option', { name: 'Rate Limit' }))
    expect(
      await within(form).findByText(
        'Adds Rate Limit to Gateway page and SSH connection. Already on Page assets, which keeps its priority.',
      ),
    ).toBeInTheDocument()
    await user.click(within(form).getByRole('button', { name: 'Apply to 2 routers' }))
    expect(await screen.findByText('Added Rate Limit to 2 routers')).toBeInTheDocument()
    expect(server.writes()).toEqual([
      { method: 'POST', path: '/api/browser-gateways/17/middlewares?dry_run=true', body: { middleware_id: 'rate-limit', priority: 100 } },
      { method: 'POST', path: '/api/browser-gateways/17/middlewares', body: { middleware_id: 'rate-limit', priority: 100 } },
    ])
  })

  it('removes a middleware from every router only after asking', async () => {
    const { user, server } = renderApp('/resources/gw17-ssh/middlewares', {
      ...routes,
      'DELETE /api/browser-gateways/17/middlewares/crowdsec': {
        body: {
          gateway_id: 17,
          middleware_id: 'crowdsec',
          dry_run: false,
          changed: [{ resource_id: 'gw17-ui', router: 'bg-r17-ui-router-auth', role: 'ui' }],
          skipped: [],
        },
      },
    })
    await user.click(await screen.findByRole('button', { name: 'Remove Crowdsec from every router' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Remove Crowdsec from this gateway?' })
    expect(within(dialog).getByText(/It comes off Gateway page\./)).toBeInTheDocument()
    expect(server.writes()).toEqual([])
    await user.click(within(dialog).getByRole('button', { name: 'Remove from 1 router' }))
    expect(await screen.findByText('Removed Crowdsec from 1 router')).toBeInTheDocument()
    expect(server.writes().map((call) => `${call.method} ${call.path}`)).toEqual([
      'DELETE /api/browser-gateways/17/middlewares/crowdsec',
    ])
  })

  it('fills the routers a middleware is missing from at its current priority', async () => {
    const { user, server } = renderApp('/resources/gw17-ssh/middlewares', {
      ...routes,
      'POST /api/browser-gateways/17/middlewares': {
        body: { gateway_id: 17, middleware_id: 'crowdsec', dry_run: false, changed: [], skipped: [] },
      },
    })
    await user.click(await screen.findByRole('button', { name: 'Add Crowdsec to SSH connection and Page assets' }))
    expect(server.writes()).toEqual([
      { method: 'POST', path: '/api/browser-gateways/17/middlewares', body: { middleware_id: 'crowdsec', priority: 200 } },
    ])
  })

  it('is not shown on an ordinary resource', async () => {
    renderApp('/resources/app1-router/middlewares')
    await screen.findByRole('table', { name: 'Middlewares on this resource' })
    expect(screen.queryByRole('table', { name: 'Routers of this gateway' })).not.toBeInTheDocument()
  })
})
