import { screen, waitFor, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'

import { makeDataSource } from '@/test/fixtures'
import { findTitle, renderApp } from '@/test/render'

const twoSources = {
  body: {
    active_source: 'pangolin',
    sources: {
      traefik: makeDataSource({ type: 'traefik', url: 'http://traefik:8080', bearer_token_set: true }),
      pangolin: makeDataSource({ basic_auth: { username: 'admin', password_set: true } }),
    },
    provider_token_set: true,
  },
}

/** Pangolin's data source with the given credential and the provider token set or not. */
function pangolinOnly(credential: boolean, providerTokenSet: boolean) {
  return {
    body: {
      active_source: 'pangolin',
      sources: { pangolin: makeDataSource({ bearer_token_set: credential }) },
      provider_token_set: providerTokenSet,
    },
  }
}

const openWarning = 'Traefik reads Pangolin\'s configuration from here without a token'

/** Opens the Traefik block, which stays one line while Pangolin is in use, and returns its form. */
async function openTraefik(user: ReturnType<typeof renderApp>['user']) {
  await user.click(await screen.findByRole('button', { name: 'Edit Traefik settings' }))
  return screen.findByRole('form', { name: 'Traefik connection' })
}

describe('Settings', () => {
  it('lists each data source and marks the one in use', async () => {
    renderApp('/settings', { 'GET /api/datasource': twoSources })
    await findTitle('Settings')
    await screen.findByRole('form', { name: 'Pangolin connection' })
    await screen.findByText('5.0.0')
    const headings = await screen.findAllByRole('heading', { level: 2 })
    expect(headings.map((heading) => heading.textContent)).toEqual([
      'Pangolin',
      'Traefik',
      'Plugin updates',
      'Traefik static configuration',
      'About',
    ])
    expect(screen.getByText('In use')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Use Traefik' })).toBeInTheDocument()
    const pangolin = screen.getByRole('form', { name: 'Pangolin connection' })
    expect(within(pangolin).getByRole('textbox', { name: 'User name' })).toHaveValue('admin')
    expect(within(pangolin).getByText('Saved. Leave empty to keep it.')).toBeInTheDocument()
    expect(within(pangolin).getByLabelText('Password')).toHaveValue('')
  })

  it('saves a source without sending saved secrets back', async () => {
    const { user, server } = renderApp('/settings', {
      'GET /api/datasource': twoSources,
      'PUT /api/datasource/pangolin': { body: {} },
    })
    const form = await screen.findByRole('form', { name: 'Pangolin connection' })
    const address = within(form).getByRole('textbox', { name: 'Address' })
    await user.clear(address)
    await user.type(address, ' http://pangolin:3001/api/v1/ ')
    await user.click(within(form).getByRole('button', { name: 'Save Pangolin settings' }))
    expect(await screen.findByText('Pangolin settings saved')).toBeInTheDocument()
    expect(server.writes()).toEqual([
      {
        method: 'PUT',
        path: '/api/datasource/pangolin',
        body: {
          type: 'pangolin',
          url: 'http://pangolin:3001/api/v1/',
          basic_auth: { username: 'admin', password: '' },
          bearer_token: '',
        },
      },
    ])
  })

  it('removes a saved token only when asked', async () => {
    const { user, server } = renderApp('/settings', {
      'GET /api/datasource': twoSources,
      'PUT /api/datasource/traefik': { body: {} },
    })
    const form = await openTraefik(user)
    await user.click(within(form).getByRole('checkbox', { name: /Remove the saved token/ }))
    await user.click(within(form).getByRole('button', { name: 'Save Traefik settings' }))
    expect(await screen.findByText('Traefik settings saved')).toBeInTheDocument()
    expect(server.writes()).toEqual([
      {
        method: 'PUT',
        path: '/api/datasource/traefik',
        body: {
          type: 'traefik',
          url: 'http://traefik:8080',
          basic_auth: { username: '', password: '' },
          bearer_token: '',
          clear_bearer_token: true,
        },
      },
    ])
    expect(within(form).getByRole('checkbox', { name: /Remove the saved token/ })).not.toBeChecked()
    expect(within(form).getByLabelText(/Bearer token/)).toBeEnabled()
  })

  it('names the static configuration file a Traefik loads', async () => {
    const { user, server } = renderApp('/settings', {
      'GET /api/datasource': twoSources,
      'PUT /api/datasource/traefik': { body: {} },
    })
    const pangolin = await screen.findByRole('form', { name: 'Pangolin connection' })
    expect(within(pangolin).queryByLabelText(/Static configuration file/)).not.toBeInTheDocument()
    const form = await openTraefik(user)
    await user.type(within(form).getByLabelText(/Static configuration file/), ' edge.yml ')
    await user.click(within(form).getByRole('button', { name: 'Save Traefik settings' }))
    expect(await screen.findByText('Traefik settings saved')).toBeInTheDocument()
    expect(server.writes()).toEqual([
      {
        method: 'PUT',
        path: '/api/datasource/traefik',
        body: {
          type: 'traefik',
          url: 'http://traefik:8080',
          basic_auth: { username: '', password: '' },
          bearer_token: '',
          static_config_path: 'edge.yml',
        },
      },
    ])
  })

  it('locks the token while a save runs, so nothing typed then is lost', async () => {
    const { user } = renderApp('/settings', {
      'GET /api/datasource': twoSources,
      'PUT /api/datasource/traefik': { body: {} },
    })
    const answer = globalThis.fetch
    const gate: { release?: () => void } = {}
    const held = new Promise<void>((resolve) => {
      gate.release = resolve
    })
    vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === 'PUT') await held
      return answer(input, init)
    })
    const form = await openTraefik(user)
    const token = within(form).getByLabelText(/Bearer token/)
    await user.type(token, 'first-token')
    await user.click(within(form).getByRole('button', { name: 'Save Traefik settings' }))
    expect(token).toBeDisabled()
    // Base UI's checkbox is a span: it marks itself disabled with data-disabled.
    expect(within(form).getByRole('checkbox', { name: /Remove the saved token/ })).toHaveAttribute('data-disabled')
    gate.release?.()
    expect(await screen.findByText('Traefik settings saved')).toBeInTheDocument()
    await waitFor(() => expect(token).toBeEnabled())
    expect(token).toHaveValue('')
  })

  it('keeps the removal asked for when saving fails', async () => {
    const { user } = renderApp('/settings', {
      'GET /api/datasource': twoSources,
      'PUT /api/datasource/traefik': { status: 500, body: { message: 'The database is busy' } },
    })
    const form = await openTraefik(user)
    await user.click(within(form).getByRole('checkbox', { name: /Remove the saved token/ }))
    await user.click(within(form).getByRole('button', { name: 'Save Traefik settings' }))
    expect(await within(form).findByText(/The database is busy/)).toBeInTheDocument()
    expect(within(form).getByRole('checkbox', { name: /Remove the saved token/ })).toBeChecked()
    expect(within(form).getByLabelText(/Bearer token/)).toBeDisabled()
  })

  it('switches to the other source', async () => {
    const { user, server } = renderApp('/settings', {
      'GET /api/datasource': twoSources,
      'PUT /api/datasource/active': { body: {} },
    })
    await user.click(await screen.findByRole('button', { name: 'Use Traefik' }))
    expect(await screen.findByText('Now reading from Traefik')).toBeInTheDocument()
    expect(server.writes()).toEqual([{ method: 'PUT', path: '/api/datasource/active', body: { name: 'traefik' } }])
  })

  it.each([
    {
      name: 'a working connection',
      answer: { body: { success: true, message: 'Pangolin answered with 2 routers' } },
      title: 'Connected',
      text: 'Pangolin answered with 2 routers',
    },
    {
      name: 'a refused connection, read from the success flag',
      answer: { status: 400, body: { success: false, error: 'connection refused' } },
      title: 'Could not connect',
      text: 'connection refused',
    },
  ])('tests the saved connection: $name', async ({ answer, title, text }) => {
    const { user, server } = renderApp('/settings', { 'POST /api/datasource/pangolin/test': answer })
    await user.click(await screen.findByRole('button', { name: 'Test the saved connection' }))
    expect(await screen.findByText(title)).toBeInTheDocument()
    expect(screen.getByText(text)).toBeInTheDocument()
    expect(server.writes()).toEqual([{ method: 'POST', path: '/api/datasource/pangolin/test', body: undefined }])
  })

  it('shows a test that could not run at all as an error', async () => {
    const { user } = renderApp('/settings', {
      'POST /api/datasource/pangolin/test': { status: 500, body: { message: 'Data source not found' } },
    })
    await user.click(await screen.findByRole('button', { name: 'Test the saved connection' }))
    expect(await screen.findByText('Data source not found')).toBeInTheDocument()
  })

  it('saves the path to Traefik static configuration', async () => {
    const { user, server } = renderApp('/settings', { 'PUT /api/plugins/configpath': { body: {} } })
    const form = await screen.findByRole('form', { name: 'Traefik static configuration' })
    const path = within(form).getByRole('textbox', { name: 'Static configuration file' })
    expect(path).toHaveValue('/etc/traefik/traefik.yml')
    await user.clear(path)
    expect(within(form).getByRole('button', { name: 'Save path' })).toBeDisabled()
    await user.type(path, '/etc/traefik/static.yml')
    await user.click(within(form).getByRole('button', { name: 'Save path' }))
    expect(await screen.findByText('Traefik static configuration path saved')).toBeInTheDocument()
    expect(server.writes()).toEqual([
      { method: 'PUT', path: '/api/plugins/configpath', body: { path: '/etc/traefik/static.yml' } },
    ])
  })

  it('confirms a static configuration found beside the saved path with Use this file', async () => {
    const found = '/etc/traefik/traefik_config.yml'
    const { user, server } = renderApp('/settings', {
      'GET /api/plugins/configpath': { body: { path: '/etc/traefik/traefik.yml', effectivePath: found, status: 'discovered' } },
      'PUT /api/plugins/configpath': { body: {} },
    })
    expect(await screen.findByText(`Reading ${found}`)).toBeInTheDocument()
    expect(screen.getByText(/only once you confirm it with Use this file/)).toBeInTheDocument()
    server.set('GET /api/plugins/configpath', { body: { path: found, effectivePath: found, status: 'found' } })
    await user.click(screen.getByRole('button', { name: 'Use this file' }))
    expect(await screen.findByText(`Using ${found} as Traefik's static configuration`)).toBeInTheDocument()
    expect(server.writes()).toEqual([{ method: 'PUT', path: '/api/plugins/configpath', body: { path: found } }])
    expect(await screen.findByRole('textbox', { name: 'Static configuration file' })).toHaveValue(found)
    expect(screen.queryByRole('button', { name: 'Use this file' })).not.toBeInTheDocument()
  })

  it('offers Use this file only for a file found beside the saved path', async () => {
    renderApp('/settings', {
      'GET /api/plugins/configpath': { body: { path: '/etc/traefik/traefik.yml', status: 'missing' } },
    })
    expect(await screen.findByText("Traefik's static configuration is not in reach")).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Use this file' })).not.toBeInTheDocument()
  })

  it('says when the static configuration is not at the saved path', async () => {
    renderApp('/settings', {
      'GET /api/plugins/configpath': { body: { path: '/etc/traefik/traefik.yml', status: 'missing' } },
    })
    expect(await screen.findByText("Traefik's static configuration is not in reach")).toBeInTheDocument()
    expect(screen.getByRole('textbox', { name: 'Static configuration file' })).toHaveValue('/etc/traefik/traefik.yml')
  })

  it('lists the plugin updates the catalogue has and applies one', async () => {
    const update = {
      name: 'badger',
      moduleName: 'github.com/fosrl/badger',
      displayName: 'Pangolin (Badger)',
      catalogueId: 'p-badger',
      pluginKey: 'badger',
      installedVersion: 'v1.8.0',
      latestVersion: 'v1.9.0',
    }
    const { user, server } = renderApp('/settings', {
      'GET /api/plugins/updates': { body: { checked: true, updates: [update] } },
      'POST /api/plugins/install': {
        body: { message: 'Plugin github.com/fosrl/badger configured. A Traefik restart is required to load the plugin.', moduleName: update.moduleName },
      },
    })
    const list = await screen.findByRole('list', { name: 'Plugin updates' })
    expect(screen.getByRole('heading', { level: 2, name: /Plugin updates/ })).toHaveTextContent('1 available')
    const row = within(list).getByRole('listitem', { name: 'badger' })
    expect(within(row).getByText('Pangolin (Badger)')).toBeInTheDocument()
    expect(within(row).getByText('v1.8.0 to v1.9.0')).toBeInTheDocument()
    expect(within(row).getByTestId('plugin-logo').querySelector('svg')).not.toBeNull()

    server.set('GET /api/plugins/updates', { body: { checked: true, updates: [] } })
    await user.click(within(row).getByRole('button', { name: 'Update badger to v1.9.0' }))
    expect(await screen.findByText(/A Traefik restart is required to load the plugin/)).toBeInTheDocument()
    expect(server.writes()).toEqual([
      {
        method: 'POST',
        path: '/api/plugins/install',
        body: { moduleName: 'github.com/fosrl/badger', version: 'v1.9.0', pluginKey: 'badger', fromVersion: 'v1.8.0' },
      },
    ])
    expect(await screen.findByText(/The catalogue has no newer version of the plugins/)).toBeInTheDocument()
  })

  it('says every plugin is current when there is no update', async () => {
    renderApp('/settings')
    expect(await screen.findByText(/The catalogue has no newer version of the plugins/)).toBeInTheDocument()
    expect(screen.getByRole('heading', { level: 2, name: /Plugin updates/ })).not.toHaveTextContent('available')
  })

  it('says updates could not be checked without the catalogue, and checks again', async () => {
    const { user, server } = renderApp('/settings', {
      'GET /api/plugins/updates': { body: { checked: false, updates: [] } },
    })
    expect(await screen.findByText(/updates could not be checked/)).toBeInTheDocument()
    expect(screen.queryByText(/The catalogue has no newer version of the plugins/)).not.toBeInTheDocument()
    server.set('GET /api/plugins/updates', { body: { checked: true, updates: [] } })
    await user.click(screen.getByRole('button', { name: 'Check again' }))
    expect(await screen.findByText(/The catalogue has no newer version of the plugins/)).toBeInTheDocument()
  })

  it('says when the check could not read the static configuration or used an old catalogue', async () => {
    renderApp('/settings', {
      'GET /api/plugins/updates': { body: { checked: true, complete: false, stale: true, updates: [] } },
    })
    expect(await screen.findByText(/plugins added to it may be missing from this check/)).toBeInTheDocument()
    expect(screen.getByText(/this check used the last copy fetched/)).toBeInTheDocument()
    expect(screen.getByText(/The catalogue has no newer version of the plugins/)).toBeInTheDocument()
  })

  it('adds no caveat to a complete check against a fresh catalogue', async () => {
    renderApp('/settings', {
      'GET /api/plugins/updates': { body: { checked: true, complete: true, stale: false, updates: [] } },
    })
    await screen.findByText(/The catalogue has no newer version of the plugins/)
    expect(screen.queryByText(/may be missing from this check/)).not.toBeInTheDocument()
    expect(screen.queryByText(/last copy fetched/)).not.toBeInTheDocument()
  })

  it('names the entry and the version an update was offered from, and shows a refusal', async () => {
    const { user, server } = renderApp('/settings', {
      'GET /api/plugins/updates': {
        body: {
          checked: true,
          complete: true,
          updates: [{ name: 'b', moduleName: 'github.com/fosrl/badger', displayName: 'Badger', catalogueId: 'p', pluginKey: 'b', installedVersion: 'v1.8.0', latestVersion: 'v1.9.0' }],
        },
      },
      'POST /api/plugins/install': { status: 409, body: { message: "The plugin 'b' changed to v1.9.0 since the update was offered, so it was not updated. Check the updates again." } },
    })
    expect(await screen.findByText('b · github.com/fosrl/badger')).toBeInTheDocument()
    await user.click(await screen.findByRole('button', { name: 'Update b to v1.9.0' }))
    expect(await screen.findByText(/changed to v1.9.0 since the update was offered/)).toBeInTheDocument()
    expect(server.writes()).toEqual([
      {
        method: 'POST',
        path: '/api/plugins/install',
        body: { moduleName: 'github.com/fosrl/badger', version: 'v1.9.0', pluginKey: 'b', fromVersion: 'v1.8.0' },
      },
    ])
  })

  it('shows why an update failed', async () => {
    const { user } = renderApp('/settings', {
      'GET /api/plugins/updates': {
        body: {
          checked: true,
          updates: [{ name: 'badger', moduleName: 'github.com/fosrl/badger', displayName: '', catalogueId: 'p', installedVersion: 'v1', latestVersion: 'v2' }],
        },
      },
      'POST /api/plugins/install': { status: 500, body: { message: 'The static configuration is read only' } },
    })
    const button = await screen.findByRole('button', { name: 'Update badger to v2' })
    await user.click(button)
    expect(await screen.findByText('The static configuration is read only')).toBeInTheDocument()
  })

  it('names the running build', async () => {
    renderApp('/settings')
    expect(await screen.findByText('5.0.0')).toBeInTheDocument()
    expect(screen.getByText('abc1234')).toBeInTheDocument()
  })
  it('warns when Pangolin needs a credential and Traefik reads this service without a token', async () => {
    renderApp('/settings', { 'GET /api/datasource': pangolinOnly(true, false) })
    const pangolin = await screen.findByRole('heading', { level: 2, name: 'Pangolin' })
    expect(pangolin).toBeInTheDocument()
    expect(await screen.findByText(openWarning)).toBeInTheDocument()
    expect(screen.getByText(/Set PROVIDER_TOKEN on Middleware Manager/)).toBeInTheDocument()
  })

  it.each([
    ['the provider token is set', pangolinOnly(true, true)],
    ['Pangolin needs no credential', pangolinOnly(false, false)],
  ])('does not warn when %s', async (_, answer) => {
    renderApp('/settings', { 'GET /api/datasource': answer })
    await screen.findByRole('form', { name: 'Pangolin connection' })
    expect(screen.queryByText(openWarning)).not.toBeInTheDocument()
  })
})
