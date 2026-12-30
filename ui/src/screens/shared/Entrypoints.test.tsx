import { screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { makeResource } from '@/test/fixtures'
import { renderApp } from '@/test/render'

import { addedBy, resourceEntrypoints } from './Entrypoints'

const status = (entrypoints: unknown) => ({
  'GET /api/traefik-config/status': {
    body: { status: 'healthy', message: 'ok', warnings: [], pangolin_mtls: [], entrypoints },
  },
})

const reporterCase = {
  source: 'traefik_api',
  entrypoints: [
    { name: 'websecure', middlewares: [{ ref: 'crowdsec@file', kind: 'crowdsec', status: 'missing' }] },
    { name: 'web', middlewares: [{ ref: 'redirect@file', kind: 'redirectscheme', status: 'enabled' }] },
  ],
  problems: [
    {
      code: 'entrypoint_file_provider_missing',
      entrypoint: 'websecure',
      middleware: 'crowdsec@file',
      message:
        "The websecure entry point adds crowdsec@file, but Traefik's static configuration declares no file provider, so Traefik cannot find it and turns off every router on websecure.",
    },
  ],
}

describe('entry point middlewares', () => {
  it('reads a resource’s entry points and what they add, once each', () => {
    expect(resourceEntrypoints(' websecure, ,web ')).toEqual(['websecure', 'web'])
    const added = addedBy(
      {
        source: 'static_file',
        entrypoints: [
          { name: 'a', middlewares: [{ ref: 'x@file', kind: '', status: 'unknown' }] },
          { name: 'b', middlewares: [{ ref: 'x@file', kind: '', status: 'unknown' }, { ref: 'y@file', kind: '', status: 'unknown' }] },
        ],
        problems: [],
      },
      ['a', 'b', 'c'],
    )
    expect(added.map((middleware) => `${middleware.entrypoint} ${middleware.ref}`)).toEqual(['a x@file', 'b y@file'])
    expect(addedBy(undefined, ['a'])).toEqual([])
  })

  it('shows on a resource what its entry point adds, and the problem with it', async () => {
    renderApp('/resources/app1-router/middlewares', status(reporterCase))
    const table = await screen.findByRole('table', { name: 'Middlewares the entry point adds' })
    expect(within(table).getByText('crowdsec@file')).toBeInTheDocument()
    expect(within(table).getByText('Traefik does not have it')).toBeInTheDocument()
    expect(within(table).queryByText('redirect@file')).not.toBeInTheDocument()
    expect(screen.getByText(/declares no file provider/)).toBeInTheDocument()
    expect(screen.getByText(/Read from Traefik's API\./)).toBeInTheDocument()
  })

  it('says a plugin loaded, not that it reaches its backend', async () => {
    renderApp(
      '/resources/app1-router/middlewares',
      status({
        source: 'traefik_api',
        entrypoints: [
          {
            name: 'websecure',
            middlewares: [
              { ref: 'crowdsec@file', kind: 'crowdsec', status: 'enabled', backend: 'unchecked' },
              { ref: 'secure@file', kind: 'headers', status: 'enabled' },
            ],
          },
        ],
        problems: [],
      }),
    )
    const table = await screen.findByRole('table', { name: 'Middlewares the entry point adds' })
    const crowdsec = within(table).getByText('crowdsec@file').closest('tr') as HTMLElement
    expect(within(crowdsec).getByText('Loaded, backend not checked')).toBeInTheDocument()
    expect(within(crowdsec).queryByText('Working')).not.toBeInTheDocument()
    const headers = within(table).getByText('secure@file').closest('tr') as HTMLElement
    expect(within(headers).getByText('Working')).toBeInTheDocument()
    expect(screen.getByText(/not that it reaches the service it calls/)).toBeInTheDocument()
  })

  it('shows nothing when the entry points add nothing, and copes with an older server', async () => {
    renderApp('/resources/app1-router/middlewares', {
      'GET /api/traefik-config/status': { body: { status: 'healthy', message: 'ok', warnings: [], pangolin_mtls: [] } },
    })
    await screen.findByRole('table', { name: 'Middlewares on this resource' })
    expect(screen.queryByRole('table', { name: 'Middlewares the entry point adds' })).not.toBeInTheDocument()
  })

  it('leaves out a problem on an entry point the resource does not use', async () => {
    renderApp('/resources/app1-router/middlewares', {
      ...status(reporterCase),
      'GET /api/resources/app1-router': { body: makeResource({ entrypoints: 'web' }) },
    })
    await screen.findByRole('table', { name: 'Middlewares the entry point adds' })
    expect(screen.queryByText(/declares no file provider/)).not.toBeInTheDocument()
  })

  it('names the problem on the dashboard', async () => {
    renderApp('/', status(reporterCase))
    expect(await screen.findByText("A problem with Traefik's entry points")).toBeInTheDocument()
  })
})
