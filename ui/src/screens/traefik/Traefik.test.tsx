import { screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { findTitle, renderApp } from '@/test/render'

describe('Traefik live view', () => {
  it('shows the routers Traefik runs, with its version', async () => {
    renderApp('/traefik/routers', {
      'GET /api/traefik/routers': {
        body: [
          {
            name: 'app1@http',
            provider: 'http',
            status: 'enabled',
            rule: 'Host(`app1.example.test`)',
            service: 'app1',
          },
          { name: 'old@file', provider: 'file', status: 'disabled', middlewares: ['a@file', 'b@file'] },
          { name: 'odd@file', provider: 'file', status: 'warning' },
          { name: 'new@file', provider: 'file' },
        ],
      },
    })
    await findTitle('Traefik live view')
    expect(await screen.findByText('Traefik 3.8.2')).toBeInTheDocument()
    const table = await screen.findByRole('table', { name: 'routers' })
    expect(within(within(table).getByRole('row', { name: /app1@http/ })).getByText('Enabled')).toBeInTheDocument()
    const old = within(table).getByRole('row', { name: /old@file/ })
    expect(within(old).getByText('Disabled')).toBeInTheDocument()
    expect(within(old).getByText('a@file, b@file')).toBeInTheDocument()
    expect(within(within(table).getByRole('row', { name: /odd@file/ })).getByText('Warning')).toBeInTheDocument()
    expect(within(within(table).getByRole('row', { name: /new@file/ })).getByText('Not reported')).toBeInTheDocument()
  })

  it('filters a list by any of its fields', async () => {
    const { user } = renderApp('/traefik/routers')
    const table = await screen.findByRole('table', { name: 'routers' })
    const filter = screen.getByRole('textbox', { name: 'Filter routers' })
    await user.type(filter, 'app1.example')
    expect(within(table).getByText('app1@http')).toBeInTheDocument()
    await user.clear(filter)
    await user.type(filter, 'nope')
    expect(await screen.findByText('No routers match that filter.')).toBeInTheDocument()
  })

  it.each([
    ['services', 'services', 'app1@http'],
    ['middlewares', 'middlewares', 'crowdsec@file'],
    ['entrypoints', 'entry points', 'websecure'],
  ])('shows the %s tab', async (tab, label, item) => {
    renderApp(`/traefik/${tab}`)
    const table = await screen.findByRole('table', { name: label })
    expect(within(table).getByText(item)).toBeInTheDocument()
  })

  it('says when Traefik reports nothing', async () => {
    renderApp('/traefik/entrypoints', { 'GET /api/traefik/entrypoints': { body: null } })
    expect(await screen.findByText('Traefik reports no entry points.')).toBeInTheDocument()
  })
})
