import { screen, waitFor, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { makeResource } from '@/test/fixtures'
import { findTitle, renderApp } from '@/test/render'

const PATH = '/resources/app1-router/middlewares'

describe('Resource middlewares', () => {
  it('shows the resource with its attached middlewares', async () => {
    renderApp(PATH)
    await findTitle('app1.example.test')
    const table = await screen.findByRole('table', { name: 'Middlewares on this resource' })
    expect(within(table).getByRole('link', { name: 'Auth' })).toHaveAttribute('href', '/middlewares/m1')
    expect(screen.getByRole('tab', { name: 'Middlewares', selected: true })).toBeInTheDocument()
  })

  it('removes an attached middleware', async () => {
    const { user, server } = renderApp(PATH, {
      'DELETE /api/resources/app1-router/middlewares/m1': { body: { message: 'Removed' } },
    })
    await user.click(await screen.findByRole('button', { name: 'Remove Auth' }))
    expect(await screen.findByText('Removed Auth')).toBeInTheDocument()
    expect(server.writes()).toEqual([
      { method: 'DELETE', path: '/api/resources/app1-router/middlewares/m1', body: undefined },
    ])
  })

  it('shows why a remove failed', async () => {
    const { user } = renderApp(PATH, {
      'DELETE /api/resources/app1-router/middlewares/m1': { status: 500, body: { message: 'Database is locked' } },
    })
    await user.click(await screen.findByRole('button', { name: 'Remove Auth' }))
    expect(await screen.findByText('Database is locked')).toBeInTheDocument()
  })

  it('adds a middleware at the chosen priority', async () => {
    const { user, server } = renderApp(PATH, {
      'GET /api/resources/app1-router': { body: makeResource() },
      'POST /api/resources/app1-router/middlewares': { body: { message: 'Added' } },
    })
    const form = await screen.findByRole('form', { name: 'Add a middleware' })
    const submit = within(form).getByRole('button', { name: 'Add middleware' })
    await user.click(submit)
    expect(await within(form).findByText('Choose a middleware to add.')).toBeInTheDocument()
    expect(server.writes()).toEqual([])
    await user.click(within(form).getByRole('combobox', { name: 'Middleware' }))
    await user.click(await screen.findByRole('option', { name: 'Auth' }))
    const priority = within(form).getByRole('textbox', { name: 'Priority' })
    await user.clear(priority)
    await user.type(priority, '250')
    await user.click(submit)
    expect(await screen.findByText('Added Auth')).toBeInTheDocument()
    expect(server.writes()).toEqual([
      { method: 'POST', path: '/api/resources/app1-router/middlewares', body: { middleware_id: 'm1', priority: 250 } },
    ])
  })

  it('offers no form when every middleware is already attached', async () => {
    renderApp(PATH)
    await screen.findByRole('table', { name: 'Middlewares on this resource' })
    await screen.findByRole('form', { name: 'Add a middleware from another provider' })
    expect(screen.queryByRole('form', { name: 'Add a middleware' })).not.toBeInTheDocument()
  })

  it('adds a middleware another provider defines, by its full Traefik name', async () => {
    const { user, server } = renderApp(PATH, {
      'POST /api/resources/app1-router/external-middlewares': { body: { message: 'Added' } },
    })
    const form = await screen.findByRole('form', { name: 'Add a middleware from another provider' })
    await user.click(within(form).getByRole('combobox', { name: 'Traefik middleware' }))
    await user.click(await screen.findByRole('option', { name: 'crowdsec@file' }))
    server.set('GET /api/resources/app1-router/external-middlewares', {
      body: [{ middleware_name: 'crowdsec@file', priority: 100, provider: 'file' }],
    })
    await user.click(within(form).getByRole('button', { name: 'Add middleware' }))
    expect(await screen.findByText('Added crowdsec@file')).toBeInTheDocument()
    expect(server.writes()).toEqual([
      {
        method: 'POST',
        path: '/api/resources/app1-router/external-middlewares',
        body: { middleware_name: 'crowdsec@file', priority: 100, provider: 'file' },
      },
    ])
    const table = await screen.findByRole('table', { name: 'Middlewares from other providers on this resource' })
    expect(within(table).getByText('crowdsec@file')).toBeInTheDocument()
    expect(
      await screen.findByText('Traefik has no other middleware loaded that could be added here.'),
    ).toBeInTheDocument()
  })

  it('removes a middleware from another provider', async () => {
    const { user, server } = renderApp(PATH, {
      'GET /api/resources/app1-router/external-middlewares': {
        body: [{ middleware_name: 'crowdsec@file', priority: 100, provider: 'file' }],
      },
      'DELETE /api/resources/app1-router/external-middlewares/crowdsec%40file': { body: {} },
    })
    await user.click(await screen.findByRole('button', { name: 'Remove crowdsec@file' }))
    expect(await screen.findByText('Removed crowdsec@file')).toBeInTheDocument()
    expect(server.writes()[0]?.path).toBe('/api/resources/app1-router/external-middlewares/crowdsec%40file')
  })

  it('locks a disabled resource and lets it be deleted', async () => {
    const disabled = makeResource({ status: 'disabled', middlewares: 'm1:Auth:200' })
    const { user, server, router } = renderApp(PATH, {
      'GET /api/resources/app1-router': { body: disabled },
      'DELETE /api/resources/app1-router': { body: { message: 'Deleted' } },
    })
    expect(await screen.findByText('This resource is disabled')).toBeInTheDocument()
    expect(screen.queryByRole('form', { name: 'Add a middleware' })).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Delete resource' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Delete app1.example.test?' })
    await user.click(within(dialog).getByRole('button', { name: 'Delete resource' }))
    expect(await screen.findByText('Deleted app1.example.test')).toBeInTheDocument()
    expect(server.writes()).toEqual([{ method: 'DELETE', path: '/api/resources/app1-router', body: undefined }])
    await waitFor(() => expect(router.state.location.search).toBe('?status=disabled'))
    expect(server.sinceFirstWrite().filter((call) => call.startsWith('GET /api/resources/app1-router'))).toEqual([])
  })

  it('moves between tabs through the address', async () => {
    const { user, router } = renderApp(PATH)
    await user.click(await screen.findByRole('tab', { name: 'Router' }))
    expect(router.state.location.pathname).toBe('/resources/app1-router/router')
  })

  it('says when the resource cannot be found', async () => {
    renderApp('/resources/nope/middlewares', {
      'GET /api/resources/nope': { status: 404, body: { message: 'Resource not found' } },
    })
    expect(await screen.findByText('Resource not found')).toBeInTheDocument()
  })
})
