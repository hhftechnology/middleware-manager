import { screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { findTitle, renderApp } from '@/test/render'

import { describeCounts } from './TraefikHealthBlock'

describe('Overview', () => {
  it('shows the counts, the data source and what Traefik reports', async () => {
    renderApp('/')
    await findTitle('Overview')
    expect(document.title).toBe('Overview · Middleware Manager')
    expect(await screen.findByText('Pangolin')).toBeInTheDocument()
    expect(screen.getByText('pangolin · http://pangolin:3001/api/v1')).toBeInTheDocument()
    const traefik = await screen.findByRole('table', { name: 'Traefik counts by protocol' })
    expect(within(traefik).getByRole('row', { name: /HTTP/ })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Open live view' })).toHaveAttribute('href', '/traefik/routers')
  })

  it('says so when the active source has no saved settings', async () => {
    renderApp('/', { 'GET /api/datasource': { body: { active_source: 'traefik', sources: {} } } })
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
    const none = { total: 0, warnings: 0, errors: 0 }
    server.set('GET /api/traefik/overview', {
      body: {
        http: { routers: one, services: one, middlewares: none },
        tcp: { routers: none, services: none, middlewares: none },
        udp: { routers: none, services: none, middlewares: none },
      },
    })
    await user.click(screen.getByRole('button', { name: 'Try again' }))
    expect(await screen.findByRole('table', { name: 'Traefik counts by protocol' })).toBeInTheDocument()
  })
})

describe('describeCounts', () => {
  it.each([
    [{ total: 6, warnings: 0, errors: 0 }, '6'],
    [{ total: 6, warnings: 1, errors: 1 }, '6, 1 error, 1 warning'],
    [{ total: 6, warnings: 2, errors: 3 }, '6, 3 errors, 2 warnings'],
  ])('describes %j', (counts, want) => {
    expect(describeCounts(counts)).toBe(want)
  })
})
