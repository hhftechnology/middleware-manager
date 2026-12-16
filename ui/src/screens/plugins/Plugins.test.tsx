import { screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { makeCataloguePlugin, makePlugin } from '@/test/fixtures'
import { findTitle, renderApp } from '@/test/render'

const MODULE = 'github.com/example/geoblock'
const geoblock = makePlugin({ name: 'geoblock', moduleName: MODULE, status: 'not_loaded', usageCount: 0 })

describe('Installed plugins', () => {
  it('shows each plugin with whether Traefik loaded it', async () => {
    renderApp('/plugins/installed', { 'GET /api/plugins': { body: [makePlugin({ usageCount: 1 }), geoblock] } })
    await findTitle('Plugins')
    const table = await screen.findByRole('table', { name: 'Installed plugins' })
    const crowdsec = within(table).getByRole('row', { name: /crowdsec/ })
    expect(within(crowdsec).getByText('Loaded')).toBeInTheDocument()
    expect(within(crowdsec).getByText('In use')).toBeInTheDocument()
    expect(screen.getByText('Restart Traefik to load new plugins')).toBeInTheDocument()
    expect(within(table).getByText('Waiting for a Traefik restart')).toBeInTheDocument()
  })

  it('says a restart is needed when the data source cannot report what Traefik loaded', async () => {
    renderApp('/plugins/installed', {
      'GET /api/plugins': { body: [makePlugin({ name: 'geoblock', moduleName: MODULE, status: 'configured' })] },
    })
    const table = await screen.findByRole('table', { name: 'Installed plugins' })
    expect(within(table).getByText('In the static configuration')).toBeInTheDocument()
    expect(screen.getByText('Restart Traefik after a plugin change')).toBeInTheDocument()
    expect(screen.queryByText('Restart Traefik to load new plugins')).not.toBeInTheDocument()
  })

  it('shows a plugin Traefik loads from its own disk as local, with no Remove', async () => {
    renderApp('/plugins/installed', {
      'GET /api/plugins': {
        body: [makePlugin({ name: 'mtlswhitelist', moduleName: 'github.com/example/mtlswhitelist', version: '', installedVersion: undefined, local: true, usageCount: 0 })],
      },
    })
    const table = await screen.findByRole('table', { name: 'Installed plugins' })
    const row = within(table).getByRole('row', { name: /mtlswhitelist/ })
    expect(within(row).getByText('Local plugin')).toBeInTheDocument()
    expect(within(row).getByText('Local')).toBeInTheDocument()
    expect(within(row).queryByRole('button', { name: /^Remove / })).not.toBeInTheDocument()
  })

  it('removes a plugin nothing uses', async () => {
    const { user, server } = renderApp('/plugins/installed', {
      'GET /api/plugins': { body: [geoblock] },
      'DELETE /api/plugins/remove': {
        body: { message: 'geoblock removed. Restart Traefik to unload it.', moduleName: MODULE },
      },
    })
    await user.click(await screen.findByRole('button', { name: 'Remove geoblock' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Remove geoblock?' })
    server.set('GET /api/plugins', { body: [] })
    await user.click(within(dialog).getByRole('button', { name: 'Remove plugin' }))
    expect(await screen.findByText('geoblock removed. Restart Traefik to unload it.')).toBeInTheDocument()
    expect(server.writes()).toEqual([{ method: 'DELETE', path: '/api/plugins/remove', body: { moduleName: MODULE } }])
    expect(await screen.findByText('No plugins installed. Add one from the catalogue.')).toBeInTheDocument()
  })
})

describe('Plugin catalogue', () => {
  const CATALOGUE = '/plugins/catalogue'

  it('installs a plugin from the catalogue', async () => {
    const { user, server } = renderApp(CATALOGUE, {
      'GET /api/plugins/catalogue': {
        body: [makeCataloguePlugin(), makeCataloguePlugin({ id: 'p2', displayName: 'Geoblock', isInstalled: true })],
      },
      'POST /api/plugins/install': {
        body: { message: 'CrowdSec Bouncer added. Restart Traefik to load it.', moduleName: 'x' },
      },
    })
    const table = await screen.findByRole('table', { name: 'Plugin catalogue' })
    expect(within(table).getByRole('link', { name: /CrowdSec Bouncer/ })).toHaveAttribute(
      'href',
      'https://plugins.traefik.io/plugins/p1/crowdsec-bouncer-traefik-plugin',
    )
    expect(within(within(table).getByRole('row', { name: /Geoblock/ })).getByText('Installed')).toBeInTheDocument()
    await user.click(within(table).getByRole('button', { name: 'Install CrowdSec Bouncer' }))
    expect(await screen.findByText('CrowdSec Bouncer added. Restart Traefik to load it.')).toBeInTheDocument()
    expect(server.writes()).toEqual([
      {
        method: 'POST',
        path: '/api/plugins/install',
        body: { moduleName: 'github.com/maxlerebourg/crowdsec-bouncer-traefik-plugin', version: 'v1.4.4' },
      },
    ])
  })

  it("offers HHF Technology's mtlswhitelist in place of the original", async () => {
    const { user, server } = renderApp(CATALOGUE, {
      'GET /api/plugins/catalogue': {
        body: [
          makeCataloguePlugin({
            id: 'o1',
            displayName: 'mTLS Whitelist',
            import: 'github.com/smerschjohann/mtlswhitelist',
            latestVersion: 'v0.4.2',
            replacedBy: 'github.com/hhftechnology/mtlswhitelist',
            replacedByVersion: 'v0.5.0',
          }),
        ],
      },
      'POST /api/plugins/install': { body: { message: 'added', moduleName: 'github.com/hhftechnology/mtlswhitelist' } },
    })
    const table = await screen.findByRole('table', { name: 'Plugin catalogue' })
    expect(within(table).getByText(/Not supported for mutual TLS/)).toBeInTheDocument()
    expect(within(table).queryByRole('button', { name: 'Install mTLS Whitelist' })).not.toBeInTheDocument()
    await user.click(
      within(table).getByRole('button', { name: "Install HHF Technology's build in place of mTLS Whitelist" }),
    )
    expect(await screen.findByText('added')).toBeInTheDocument()
    expect(server.writes()).toEqual([
      {
        method: 'POST',
        path: '/api/plugins/install',
        body: { moduleName: 'github.com/hhftechnology/mtlswhitelist', version: 'v0.5.0' },
      },
    ])
  })

  it('searches the catalogue and shows only the most starred until then', async () => {
    const many = Array.from({ length: 30 }, (_, index) =>
      makeCataloguePlugin({ id: `p${index}`, displayName: `Plugin ${index}`, summary: 'Does things', stars: index }),
    )
    const { user } = renderApp(CATALOGUE, { 'GET /api/plugins/catalogue': { body: many } })
    expect(await screen.findByText('Showing the 25 most starred of 30. Search to narrow it down.')).toBeInTheDocument()
    await user.type(screen.getByRole('textbox', { name: 'Search the catalogue' }), 'Plugin 3')
    expect(screen.getByRole('link', { name: /Plugin 3/ })).toBeInTheDocument()
    await user.type(screen.getByRole('textbox', { name: 'Search the catalogue' }), 'zzz')
    expect(await screen.findByText('No plugin matches that search.')).toBeInTheDocument()
  })

  it('says calmly when the catalogue is out of reach and tries again', async () => {
    const { user, server } = renderApp(CATALOGUE, {
      'GET /api/plugins/catalogue': { status: 502, body: { message: 'no route to host' } },
    })
    expect(await screen.findByText('The plugin catalogue is out of reach')).toBeInTheDocument()
    server.set('GET /api/plugins/catalogue', { body: [makeCataloguePlugin()] })
    await user.click(screen.getByRole('button', { name: 'Try again' }))
    expect(await screen.findByRole('table', { name: 'Plugin catalogue' })).toBeInTheDocument()
  })

  it('shows why an install failed', async () => {
    const { user } = renderApp(CATALOGUE, {
      'GET /api/plugins/catalogue': { body: [makeCataloguePlugin()] },
      'POST /api/plugins/install': { status: 500, body: { message: 'The static configuration is read only' } },
    })
    await user.click(await screen.findByRole('button', { name: 'Install CrowdSec Bouncer' }))
    expect(await screen.findByText('The static configuration is read only')).toBeInTheDocument()
  })
})
