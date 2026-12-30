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

  // CodeRabbit on PR 145: a protection on some of a gateway's routers read
  // the same as one on all of them.
  it('says when a protection is on only some of the routers', async () => {
    const partial = [
      router(18, 'ui', { secure_headers_enabled: true, mtls_enabled: true }),
      router(18, 'assets', { mtls_enabled: true }),
      router(18, 'vnc', { mtls_enabled: true }),
    ]
    renderApp('/resources', {
      'GET /api/resources?status=active': { body: partial },
      'GET /api/resources?status=all': { body: partial },
    })
    const table = await screen.findByRole('table', { name: 'Resources' })
    expect(await within(table).findByText('mTLS, Secure headers (1 of 3 routers)')).toBeInTheDocument()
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

const fillPreview = {
  gateway_id: 17,
  middleware_id: 'crowdsec',
  dry_run: true,
  changed: [
    { resource_id: 'gw17-assets', router: 'bg-r17-assets-router-auth', role: 'assets' },
    { resource_id: 'gw17-ssh', router: 'bg-r17-ssh-router-auth', role: 'ssh' },
  ],
  skipped: [{ resource_id: 'gw17-ui', router: 'bg-r17-ui-router-auth', role: 'ui', reason: 'already_assigned' }],
  revision: 'rev-fill',
}

describe('the gateway panel on a gateway router', () => {
  const routes = {
    'GET /api/resources?status=active': { body: list },
    'GET /api/resources?status=all': { body: list },
    'GET /api/resources/gw17-ssh': { body: ssh[2] },
    'GET /api/resources/gw17-ssh/external-middlewares': { body: [] },
    'GET /api/traefik/middlewares': {
      body: [
        { name: 'crowdsec@file', provider: 'file', type: 'plugin', status: 'enabled' },
        { name: 'crowdsec@http', provider: 'http', type: 'plugin', status: 'enabled' },
        { name: 'chain-redirect@internal', provider: 'internal', type: 'chain', status: 'enabled' },
      ],
    },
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

  it('offers no gateway-wide change until every router of the gateway is read', async () => {
    renderApp('/resources/gw17-ssh/middlewares', {
      ...routes,
      'GET /api/resources?status=all': { status: 500, body: { message: 'the list could not be read' } },
    })
    expect(await screen.findByText("Couldn't load this gateway's routers")).toBeInTheDocument()
    expect(screen.queryByRole('table', { name: 'Routers of this gateway' })).not.toBeInTheDocument()
    expect(screen.queryByText(/serves this gateway as 1 router/)).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /every router/i })).not.toBeInTheDocument()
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
      revision: 'rev-1',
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
      { method: 'POST', path: '/api/browser-gateways/17/middlewares', body: { middleware_id: 'rate-limit', priority: 100, revision: 'rev-1' } },
    ])
  })

  it('removes a middleware from every router only after asking, bound to what it showed', async () => {
    const removal = {
      gateway_id: 17,
      middleware_id: 'crowdsec',
      changed: [{ resource_id: 'gw17-ui', router: 'bg-r17-ui-router-auth', role: 'ui' }],
      skipped: [],
      revision: 'rev-rm',
    }
    const { user, server } = renderApp('/resources/gw17-ssh/middlewares', {
      ...routes,
      'DELETE /api/browser-gateways/17/middlewares/crowdsec?dry_run=true': { body: { ...removal, dry_run: true } },
      'DELETE /api/browser-gateways/17/middlewares/crowdsec?revision=rev-rm': { body: { ...removal, dry_run: false } },
    })
    await user.click(await screen.findByRole('button', { name: 'Remove Crowdsec from every router' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Remove Crowdsec from this gateway?' })
    expect(within(dialog).getByText(/It comes off Gateway page\./)).toBeInTheDocument()
    expect(server.writes()).toEqual([])
    await user.click(within(dialog).getByRole('button', { name: 'Remove from 1 router' }))
    expect(await screen.findByText('Removed Crowdsec from 1 router')).toBeInTheDocument()
    expect(server.writes().map((call) => `${call.method} ${call.path}`)).toEqual([
      'DELETE /api/browser-gateways/17/middlewares/crowdsec?dry_run=true',
      'DELETE /api/browser-gateways/17/middlewares/crowdsec?revision=rev-rm',
    ])
  })

  it('fills the routers a middleware is missing from at its current priority', async () => {
    const { user, server } = renderApp('/resources/gw17-ssh/middlewares', {
      ...routes,
      'POST /api/browser-gateways/17/middlewares?dry_run=true': { body: fillPreview },
      'POST /api/browser-gateways/17/middlewares': { body: { ...fillPreview, dry_run: false } },
    })
    await user.click(await screen.findByRole('button', { name: 'Add Crowdsec to SSH connection and Page assets' }))
    expect(await screen.findByText('Added Crowdsec to 2 routers')).toBeInTheDocument()
    expect(server.writes()).toEqual([
      { method: 'POST', path: '/api/browser-gateways/17/middlewares?dry_run=true', body: { middleware_id: 'crowdsec', priority: 200 } },
      { method: 'POST', path: '/api/browser-gateways/17/middlewares', body: { middleware_id: 'crowdsec', priority: 200, revision: 'rev-fill' } },
    ])
  })

  // CodeRabbit on PR 145: a router whose entry point already adds the
  // middleware is skipped by the server, and that is not the gateway changing.
  it('fills the other routers when one already gets the middleware from its entry point', async () => {
    const preview = {
      ...fillPreview,
      changed: [fillPreview.changed[1]],
      skipped: [...fillPreview.skipped, { ...fillPreview.changed[0], reason: 'entrypoint' }],
    }
    const { user, server } = renderApp('/resources/gw17-ssh/middlewares', {
      ...routes,
      'POST /api/browser-gateways/17/middlewares?dry_run=true': { body: preview },
      'POST /api/browser-gateways/17/middlewares': { body: { ...preview, dry_run: false } },
    })
    await user.click(await screen.findByRole('button', { name: 'Add Crowdsec to SSH connection and Page assets' }))
    expect(await screen.findByText('Added Crowdsec to 1 router')).toBeInTheDocument()
    expect(server.writes().map((call) => `${call.method} ${call.path}`)).toEqual([
      'POST /api/browser-gateways/17/middlewares?dry_run=true',
      'POST /api/browser-gateways/17/middlewares',
    ])
  })

  // Review finding 5: the table is what the person saw. If the server no
  // longer names the same routers, nothing is changed and they are told.
  it('changes nothing when the gateway is no longer what the table showed', async () => {
    const { user, server } = renderApp('/resources/gw17-ssh/middlewares', {
      ...routes,
      'POST /api/browser-gateways/17/middlewares?dry_run=true': {
        body: { ...fillPreview, changed: [fillPreview.changed[0]] },
      },
    })
    await user.click(await screen.findByRole('button', { name: 'Add Crowdsec to SSH connection and Page assets' }))
    expect(await screen.findByText(/This gateway changed since it was shown here, so nothing was changed/)).toBeInTheDocument()
    expect(server.writes().map((call) => `${call.method} ${call.path}`)).toEqual(['POST /api/browser-gateways/17/middlewares?dry_run=true'])
  })

  it('shows the refusal when the gateway changed between the preview and the apply', async () => {
    const preview = {
      gateway_id: 17,
      middleware_id: 'rate-limit',
      dry_run: true,
      changed: [{ resource_id: 'gw17-ui', router: 'bg-r17-ui-router-auth', role: 'ui' }],
      skipped: [],
      revision: 'rev-old',
    }
    const { user } = renderApp('/resources/gw17-ssh/middlewares', {
      ...routes,
      'POST /api/browser-gateways/17/middlewares?dry_run=true': { body: preview },
      'POST /api/browser-gateways/17/middlewares': {
        status: 409,
        body: { code: 'conflict', status: 409, message: 'The gateway changed since the preview.' },
      },
    })
    const form = await screen.findByRole('form', { name: 'Apply a middleware to every router of this gateway' })
    await user.click(within(form).getByRole('combobox'))
    await user.click(await screen.findByRole('option', { name: 'Rate Limit' }))
    await user.click(await within(form).findByRole('button', { name: 'Apply to 1 router' }))
    expect(await screen.findByText('The gateway changed since the preview.')).toBeInTheDocument()
  })

  // Review finding 7: a middleware from another provider is part of the
  // gateway's coverage and can be applied to every router.
  it('counts and applies a middleware from another provider, such as crowdsec@file', async () => {
    const withExternal = [
      router(17, 'ui', { external_middlewares: 'crowdsec@file:150:file' }),
      router(17, 'assets'),
      router(17, 'ssh'),
    ]
    const preview = {
      gateway_id: 17,
      middleware_name: 'crowdsec@file',
      dry_run: true,
      changed: [
        { resource_id: 'gw17-assets', router: 'bg-r17-assets-router-auth', role: 'assets' },
        { resource_id: 'gw17-ssh', router: 'bg-r17-ssh-router-auth', role: 'ssh' },
      ],
      skipped: [{ resource_id: 'gw17-ui', router: 'bg-r17-ui-router-auth', role: 'ui', reason: 'already_assigned' }],
      revision: 'rev-ext',
    }
    const { user, server } = renderApp('/resources/gw17-ssh/middlewares', {
      ...routes,
      'GET /api/resources?status=all': { body: [app, ...withExternal] },
      'GET /api/resources/gw17-ssh': { body: withExternal[2] },
      'POST /api/browser-gateways/17/external-middlewares?dry_run=true': { body: preview },
      'POST /api/browser-gateways/17/external-middlewares': { body: { ...preview, dry_run: false } },
    })
    const coverage = await screen.findByRole('table', { name: 'Middlewares across this gateway' })
    expect(within(coverage).getByText('crowdsec@file')).toBeInTheDocument()
    expect(within(coverage).getByText('1 of 3: not on SSH connection and Page assets')).toBeInTheDocument()

    const form = screen.getByRole('form', { name: 'Apply a middleware to every router of this gateway' })
    await user.click(within(form).getByRole('combobox'))
    expect(screen.queryByRole('option', { name: 'crowdsec@http' })).not.toBeInTheDocument()
    expect(screen.queryByRole('option', { name: 'chain-redirect@internal' })).not.toBeInTheDocument()
    await user.click(await screen.findByRole('option', { name: 'crowdsec@file' }))
    expect(await within(form).findByText(/Adds crowdsec@file to SSH connection and Page assets\./)).toBeInTheDocument()
    await user.click(within(form).getByRole('button', { name: 'Apply to 2 routers' }))
    expect(await screen.findByText('Added crowdsec@file to 2 routers')).toBeInTheDocument()
    expect(server.writes().at(-1)).toEqual({
      method: 'POST',
      path: '/api/browser-gateways/17/external-middlewares',
      body: { middleware_name: 'crowdsec@file', priority: 100, revision: 'rev-ext' },
    })
  })

  it('is not shown on an ordinary resource', async () => {
    renderApp('/resources/app1-router/middlewares')
    await screen.findByRole('table', { name: 'Middlewares on this resource' })
    expect(screen.queryByRole('table', { name: 'Routers of this gateway' })).not.toBeInTheDocument()
  })
})
