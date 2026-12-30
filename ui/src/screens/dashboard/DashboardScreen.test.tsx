import { screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { findTitle, renderApp } from '@/test/render'

const none = { total: 0, warnings: 0, errors: 0 }

/** A dashboard block, found by its title once its heading is on screen. */
async function block(title: string): Promise<HTMLElement> {
  await screen.findByRole('heading', { level: 2, name: title })
  const found = document.querySelector<HTMLElement>(`[data-block="${title}"]`)
  if (!found) throw new Error(`No dashboard block called ${title}`)
  return found
}

describe('Dashboard', () => {
  it('shows the counts, the data source and what Traefik reports', async () => {
    renderApp('/', {
      'GET /api/traefik/overview': {
        body: {
          http: {
            routers: { total: 6, warnings: 1, errors: 2 },
            services: { total: 4, warnings: 0, errors: 0 },
            middlewares: { total: 0, warnings: 0, errors: 0 },
          },
          tcp: { routers: none, services: none, middlewares: none },
          udp: { routers: none, services: none, middlewares: none },
          features: { tracing: '', metrics: 'prometheus', accessLog: true },
          providers: ['Docker', 'File'],
        },
      },
    })
    await findTitle('Dashboard')
    expect(document.title).toBe('Dashboard · middleware-manager')
    expect(await screen.findByText('Pangolin')).toBeInTheDocument()
    expect(screen.getByText('pangolin · http://pangolin:3001/api/v1')).toBeInTheDocument()

    const health = await screen.findByRole('table', { name: 'Traefik health' })
    const rows = within(health)
      .getAllByRole('row')
      .slice(1)
      .map((row) => within(row).getAllByRole('cell').map((cell) => cell.textContent))
    expect(rows).toEqual([
      ['HTTP routers', '6', '1', '2', '2 with errors'],
      ['HTTP services', '4', '0', '0', 'All fine'],
      ['HTTP middlewares', '0', '0', '0', 'None'],
      ['TCP routers', '0', '0', '0', 'None'],
      ['TCP services', '0', '0', '0', 'None'],
      ['TCP middlewares', '0', '0', '0', 'None'],
      // UDP has no middlewares in Traefik, so it has no row for them.
      ['UDP routers', '0', '0', '0', 'None'],
      ['UDP services', '0', '0', '0', 'None'],
    ])
    expect(within(health).getByRole('link', { name: 'HTTP routers' })).toHaveAttribute('href', '/traefik/routers')

    const entrypoints = await block('Entry points')
    expect(await within(entrypoints).findByText(':443')).toBeInTheDocument()
    const features = await block('Features')
    expect(within(features).getAllByText(/^(Off|On|Prometheus)$/).map((value) => value.textContent)).toEqual([
      'Off',
      'Prometheus',
      'On',
    ])
    const providers = screen.getByRole('list', { name: 'Providers' })
    expect(within(providers).getAllByRole('listitem').map((item) => item.textContent)).toEqual(['Docker', 'File'])
  })

  it('says so when Traefik reports no entry points and no providers', async () => {
    renderApp('/', {
      'GET /api/traefik/entrypoints': { body: null },
      'GET /api/traefik/overview': {
        body: {
          http: { routers: none, services: none, middlewares: none },
          tcp: { routers: none, services: none, middlewares: none },
          udp: { routers: none, services: none, middlewares: none },
        },
      },
    })
    expect(await screen.findByText('Traefik reports no entry points.')).toBeInTheDocument()
    expect(await screen.findByText('Traefik reports no providers.')).toBeInTheDocument()
    const features = await block('Features')
    expect(within(features).getAllByText('Off')).toHaveLength(3)
  })

  it('says so when the active source has no saved settings', async () => {
    renderApp('/', { 'GET /api/datasource': { body: { active_source: 'traefik', sources: {}, provider_token_set: false } } })
    expect(await screen.findByText('The active source has no saved settings yet.')).toBeInTheDocument()
  })

  it('shows the proxy warnings with their router', async () => {
    renderApp('/', {
      'GET /api/traefik-config/status': {
        body: {
          status: 'ok',
          message: '',
          warnings: [
            { code: 'file_provider_reference', message: 'crowdsec@file is not defined', router: 'app1' },
            { code: 'other', message: 'Second thing' },
          ],
          pangolin_mtls: [],
        },
      },
    })
    expect(await screen.findByText('2 things to know about the proxy config')).toBeInTheDocument()
    expect(screen.getByText('app1: crowdsec@file is not defined')).toBeInTheDocument()
  })

  it('offers to try again when Traefik cannot be read', async () => {
    const { server, user } = renderApp('/', {
      'GET /api/traefik/overview': { status: 502, body: { message: 'Traefik is not answering' } },
    })
    expect(await screen.findByText("Couldn't load Traefik's overview")).toBeInTheDocument()
    expect(screen.getByText('Traefik is not answering')).toBeInTheDocument()
    const one = { total: 1, warnings: 0, errors: 0 }
    server.set('GET /api/traefik/overview', {
      body: {
        http: { routers: one, services: one, middlewares: none },
        tcp: { routers: none, services: none, middlewares: none },
        udp: { routers: none, services: none, middlewares: none },
      },
    })
    await user.click(within(await block('Traefik')).getByRole('button', { name: 'Try again' }))
    const health = await screen.findByRole('table', { name: 'Traefik health' })
    expect(within(within(health).getByRole('link', { name: 'HTTP routers' }).closest('tr') as HTMLElement).getByText('All fine')).toBeInTheDocument()
  })
})
