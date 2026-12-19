import { fireEvent, screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { makeCataloguePlugin, makePlugin } from '@/test/fixtures'
import { findTitle, renderApp } from '@/test/render'

const MODULE = 'github.com/example/geoblock'
const geoblock = makePlugin({ name: 'geoblock', moduleName: MODULE, status: 'not_loaded', usageCount: 0 })
const badger = makePlugin({
  name: 'badger',
  moduleName: 'github.com/fosrl/badger',
  version: 'v1.8.0',
  installedVersion: 'v1.8.0',
  status: 'configured',
  usageCount: 0,
})

/** The card of one plugin in a list of cards. */
function card(list: HTMLElement, name: string | RegExp): HTMLElement {
  return within(list).getByRole('listitem', { name })
}

describe('Installed plugins', () => {
  it('shows each plugin as a card with whether Traefik loaded it', async () => {
    renderApp('/plugins/installed', {
      'GET /api/plugins': { body: [makePlugin({ usageCount: 1 }), geoblock] },
    })
    await findTitle('Plugins')
    const list = await screen.findByRole('list', { name: 'Installed plugins' })
    expect(within(list).getAllByRole('listitem')).toHaveLength(2)
    const crowdsec = card(list, 'crowdsec')
    expect(within(crowdsec).getByRole('heading', { name: 'crowdsec', level: 3 })).toBeInTheDocument()
    expect(within(crowdsec).getByText('Loaded')).toBeInTheDocument()
    expect(within(crowdsec).getByText('In use')).toBeInTheDocument()
    expect(within(crowdsec).getByText('Used by 1 middleware')).toBeInTheDocument()
    expect(within(crowdsec).getByText('v1.4.4')).toBeInTheDocument()
    expect(screen.getByText('Restart Traefik to load new plugins')).toBeInTheDocument()
    expect(within(card(list, 'geoblock')).getByText('Waiting for a Traefik restart')).toBeInTheDocument()
    expect(within(card(list, 'geoblock')).getByText('No middleware uses it')).toBeInTheDocument()
  })

  it('lists a plugin added to the static configuration by hand', async () => {
    renderApp('/plugins/installed', { 'GET /api/plugins': { body: [badger] } })
    const list = await screen.findByRole('list', { name: 'Installed plugins' })
    const item = card(list, 'badger')
    expect(within(item).getByText('github.com/fosrl/badger')).toBeInTheDocument()
    expect(within(item).getByText('v1.8.0')).toBeInTheDocument()
    expect(within(item).getByText('In the static configuration')).toBeInTheDocument()
    expect(screen.queryByText('No plugins installed. Add one from the catalogue.')).not.toBeInTheDocument()
  })

  it('shows the catalogue logo and summary on an installed plugin, and initials without one', async () => {
    renderApp('/plugins/installed', {
      'GET /api/plugins': { body: [badger, geoblock] },
      'GET /api/plugins/catalogue': {
        body: [
          makeCataloguePlugin({
            id: 'p-badger',
            displayName: 'Pangolin (Badger)',
            import: 'github.com/fosrl/badger',
            summary: 'Middleware auth bouncer for Pangolin',
            hasIcon: true,
          }),
        ],
      },
    })
    const list = await screen.findByRole('list', { name: 'Installed plugins' })
    expect(await within(card(list, 'badger')).findByText('Middleware auth bouncer for Pangolin')).toBeInTheDocument()
    const logo = within(card(list, 'badger')).getByTestId('plugin-logo')
    expect(logo.querySelector('img')).toHaveAttribute('src', '/api/plugins/catalogue/p-badger/icon')
    expect(within(card(list, 'geoblock')).getByTestId('plugin-logo')).toHaveTextContent('G')
  })

  it('draws initials when a logo does not load', async () => {
    renderApp('/plugins/installed', {
      'GET /api/plugins': { body: [badger] },
      'GET /api/plugins/catalogue': {
        body: [makeCataloguePlugin({ id: 'p-badger', displayName: 'Pangolin (Badger)', import: 'github.com/fosrl/badger', hasIcon: true })],
      },
    })
    const list = await screen.findByRole('list', { name: 'Installed plugins' })
    const logo = within(card(list, 'badger')).getByTestId('plugin-logo')
    const image = await within(logo).findByRole('presentation', { hidden: true })
    fireEvent.error(image)
    expect(logo).toHaveTextContent('PB')
    expect(logo.querySelector('img')).toBeNull()
  })

  it('says a restart is needed when the data source cannot report what Traefik loaded', async () => {
    renderApp('/plugins/installed', {
      'GET /api/plugins': { body: [makePlugin({ name: 'geoblock', moduleName: MODULE, status: 'configured' })] },
    })
    const list = await screen.findByRole('list', { name: 'Installed plugins' })
    expect(within(list).getByText('In the static configuration')).toBeInTheDocument()
    expect(screen.getByText('Restart Traefik after a plugin change')).toBeInTheDocument()
    expect(screen.queryByText('Restart Traefik to load new plugins')).not.toBeInTheDocument()
  })

  it('shows a plugin Traefik loads from its own disk as local, with no Remove', async () => {
    renderApp('/plugins/installed', {
      'GET /api/plugins': {
        body: [makePlugin({ name: 'mtlswhitelist', moduleName: 'github.com/example/mtlswhitelist', version: '', installedVersion: undefined, local: true, usageCount: 0 })],
      },
    })
    const list = await screen.findByRole('list', { name: 'Installed plugins' })
    const item = card(list, 'mtlswhitelist')
    expect(within(item).getByText('Local plugin')).toBeInTheDocument()
    expect(within(item).getByText('Local')).toBeInTheDocument()
    expect(within(item).queryByRole('button', { name: /^Remove / })).not.toBeInTheDocument()
  })

  it('says when the static configuration is missing, so an empty list is not read as no plugins', async () => {
    renderApp('/plugins/installed', {
      'GET /api/plugins': { body: [] },
      'GET /api/plugins/configpath': { body: { path: '/etc/traefik/traefik.yml', effectivePath: '/etc/traefik/traefik.yml', status: 'missing' } },
    })
    expect(await screen.findByText("Traefik's static configuration is not in reach")).toBeInTheDocument()
    expect(screen.getByText(/There is no file at \/etc\/traefik\/traefik.yml/)).toBeInTheDocument()
    expect(screen.getByText('No plugins installed. Add one from the catalogue.')).toBeInTheDocument()
  })

  it('names the file read in place of a missing one', async () => {
    renderApp('/plugins/installed', {
      'GET /api/plugins': { body: [badger] },
      'GET /api/plugins/configpath': {
        body: { path: '/etc/traefik/traefik.yml', effectivePath: '/etc/traefik/traefik_config.yml', status: 'discovered' },
      },
    })
    expect(await screen.findByText('Reading /etc/traefik/traefik_config.yml')).toBeInTheDocument()
  })

  it('says nothing about the file when the configured one is in use', async () => {
    renderApp('/plugins/installed', { 'GET /api/plugins': { body: [badger] } })
    await screen.findByRole('list', { name: 'Installed plugins' })
    expect(screen.queryByText(/static configuration is not in reach/)).not.toBeInTheDocument()
    expect(screen.queryByText(/^Reading /)).not.toBeInTheDocument()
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

  it('shows plugins as cards and installs one', async () => {
    const { user, server } = renderApp(CATALOGUE, {
      'GET /api/plugins/catalogue': {
        body: [makeCataloguePlugin(), makeCataloguePlugin({ id: 'p2', displayName: 'Geoblock', isInstalled: true, stars: 12 })],
      },
      'POST /api/plugins/install': {
        body: { message: 'CrowdSec Bouncer added. Restart Traefik to load it.', moduleName: 'x' },
      },
    })
    const list = await screen.findByRole('list', { name: 'Plugin catalogue' })
    const crowdsec = card(list, 'CrowdSec Bouncer')
    expect(within(crowdsec).getByRole('link', { name: /CrowdSec Bouncer/ })).toHaveAttribute(
      'href',
      'https://plugins.traefik.io/plugins/p1/crowdsec-bouncer-traefik-plugin',
    )
    expect(within(crowdsec).getByText('Blocks bad IPs with CrowdSec')).toBeInTheDocument()
    expect(within(crowdsec).getByLabelText('300 stars')).toBeInTheDocument()
    expect(within(crowdsec).getByText(/by maxlerebourg/)).toBeInTheDocument()
    expect(within(crowdsec).getByTestId('plugin-logo')).toHaveTextContent('CB')
    expect(within(card(list, 'Geoblock')).getByText('Installed')).toBeInTheDocument()
    await user.click(within(crowdsec).getByRole('button', { name: 'Install CrowdSec Bouncer' }))
    expect(await screen.findByText('CrowdSec Bouncer added. Restart Traefik to load it.')).toBeInTheDocument()
    expect(server.writes()).toEqual([
      {
        method: 'POST',
        path: '/api/plugins/install',
        body: { moduleName: 'github.com/maxlerebourg/crowdsec-bouncer-traefik-plugin', version: 'v1.4.4' },
      },
    ])
  })

  it('loads a logo from this server only for a plugin that has one', async () => {
    renderApp(CATALOGUE, {
      'GET /api/plugins/catalogue': {
        body: [makeCataloguePlugin({ id: 'with', displayName: 'With Logo', hasIcon: true }), makeCataloguePlugin({ id: 'without', displayName: 'Without Logo' })],
      },
    })
    const list = await screen.findByRole('list', { name: 'Plugin catalogue' })
    expect(within(card(list, 'With Logo')).getByTestId('plugin-logo').querySelector('img')).toHaveAttribute(
      'src',
      '/api/plugins/catalogue/with/icon',
    )
    expect(within(card(list, 'Without Logo')).getByTestId('plugin-logo').querySelector('img')).toBeNull()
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
    const list = await screen.findByRole('list', { name: 'Plugin catalogue' })
    expect(within(list).getByText(/Not supported for mutual TLS/)).toBeInTheDocument()
    expect(within(list).queryByRole('button', { name: 'Install mTLS Whitelist' })).not.toBeInTheDocument()
    await user.click(within(list).getByRole('button', { name: "Install HHF Technology's build in place of mTLS Whitelist" }))
    expect(await screen.findByText('added')).toBeInTheDocument()
    expect(server.writes()).toEqual([
      {
        method: 'POST',
        path: '/api/plugins/install',
        body: { moduleName: 'github.com/hhftechnology/mtlswhitelist', version: 'v0.5.0' },
      },
    ])
  })

  it('pages through the whole catalogue, most starred first', async () => {
    const many = Array.from({ length: 30 }, (_, index) =>
      makeCataloguePlugin({ id: `p${index}`, displayName: `Plugin ${index}`, summary: 'Does things', stars: index }),
    )
    const { user } = renderApp(CATALOGUE, { 'GET /api/plugins/catalogue': { body: many } })
    const list = await screen.findByRole('list', { name: 'Plugin catalogue' })
    expect(within(list).getAllByRole('listitem')).toHaveLength(24)
    expect(within(list).getAllByRole('listitem')[0]).toHaveAccessibleName('Plugin 29')
    const pages = screen.getByRole('navigation', { name: 'Catalogue pages' })
    expect(within(pages).getByText(/1\s*–\s*24 of 30 items/)).toBeInTheDocument()
    expect(within(pages).getByRole('button', { name: 'Previous page' })).toBeDisabled()

    await user.click(within(pages).getByRole('button', { name: 'Next page' }))
    const second = within(screen.getByRole('list', { name: 'Plugin catalogue' })).getAllByRole('listitem')
    expect(second).toHaveLength(6)
    expect(second[0]).toHaveAccessibleName('Plugin 5')
    expect(second.at(-1)).toHaveAccessibleName('Plugin 0')
    expect(within(pages).getByRole('button', { name: 'Next page' })).toBeDisabled()

    await user.click(within(pages).getByRole('button', { name: 'Previous page' }))
    expect(within(screen.getByRole('list', { name: 'Plugin catalogue' })).getAllByRole('listitem')[0]).toHaveAccessibleName('Plugin 29')
  })

  it('starts a search on its first page', async () => {
    const many = Array.from({ length: 30 }, (_, index) =>
      makeCataloguePlugin({ id: `p${index}`, displayName: `Plugin ${index}`, summary: 'Does things', stars: index }),
    )
    const { user } = renderApp(CATALOGUE, { 'GET /api/plugins/catalogue': { body: many } })
    await screen.findByRole('list', { name: 'Plugin catalogue' })
    await user.click(screen.getByRole('button', { name: 'Next page' }))
    await user.type(screen.getByRole('textbox', { name: 'Search the catalogue' }), 'Plugin 3')
    const list = screen.getByRole('list', { name: 'Plugin catalogue' })
    expect(within(list).getAllByRole('listitem').map((item) => item.getAttribute('aria-label'))).toEqual(['Plugin 3'])
    await user.type(screen.getByRole('textbox', { name: 'Search the catalogue' }), 'zzz')
    expect(await screen.findByText('No plugin matches that search.')).toBeInTheDocument()
    expect(screen.queryByRole('navigation', { name: 'Catalogue pages' })).not.toBeInTheDocument()
  })

  it('says calmly when the catalogue is out of reach and tries again', async () => {
    const { user, server } = renderApp(CATALOGUE, {
      'GET /api/plugins/catalogue': { status: 502, body: { message: 'no route to host' } },
    })
    expect(await screen.findByText('The plugin catalogue is out of reach')).toBeInTheDocument()
    server.set('GET /api/plugins/catalogue', { body: [makeCataloguePlugin()] })
    await user.click(screen.getByRole('button', { name: 'Try again' }))
    expect(await screen.findByRole('list', { name: 'Plugin catalogue' })).toBeInTheDocument()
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
