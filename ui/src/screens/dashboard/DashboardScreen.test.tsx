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

    const http = await block('HTTP')
    expect(within(http).getByRole('img', { name: 'HTTP routers: 6 in all, 3 fine, 1 with a warning, 2 with errors' })).toBeInTheDocument()
    const routers = within(http).getByRole('list', { name: 'Routers by status' })
    expect(within(routers).getAllByRole('listitem').map((item) => item.textContent)).toEqual([
      'Success3',
      'Warnings1',
      'Errors2',
    ])
    expect(within(http).getAllByRole('link', { name: 'Explore' }).map((link) => link.getAttribute('href'))).toEqual([
      '/traefik/routers',
      '/traefik/services',
      '/traefik/middlewares',
    ])
    // UDP has no middlewares in Traefik, so it has no card for them.
    const udp = await block('UDP')
    expect(within(udp).queryByRole('heading', { name: 'Middlewares' })).not.toBeInTheDocument()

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
    expect(await screen.findByRole('img', { name: 'HTTP routers: 1 in all, 1 fine, 0 with warnings, 0 with errors' })).toBeInTheDocument()
  })

  it('links to the project outside the app', async () => {
    renderApp('/')
    const project = await block('Project')
    expect(within(project).getByText('middleware-manager')).toBeInTheDocument()
    const links = within(within(project).getByRole('list', { name: 'Project links' })).getAllByRole('link')
    expect(links.map((link) => [link.textContent, link.getAttribute('href'), link.getAttribute('target'), link.getAttribute('rel')])).toEqual([
      ['Documentation(opens in new tab)', 'https://forum.hhf.technology/c/docs/middleware-manager-docs/111', '_blank', 'noopener noreferrer'],
      ['Source on GitHub(opens in new tab)', 'https://github.com/hhftechnology/middleware-manager', '_blank', 'noopener noreferrer'],
      ['Community forum(opens in new tab)', 'https://forum.hhf.technology', '_blank', 'noopener noreferrer'],
    ])
  })
})
