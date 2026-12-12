import { screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { findTitle, renderApp } from '@/test/render'

const auth = { id: 'm1', name: 'Auth', type: 'basicAuth', config: { users: [] } }

describe('Middlewares list', () => {
  it('lists each middleware with how many resources use it', async () => {
    renderApp('/middlewares', {
      'GET /api/middlewares': { body: [auth, { id: 'm2', name: 'Slow down', type: 'rateLimit', config: {} }] },
    })
    await findTitle('Middlewares')
    const table = await screen.findByRole('table', { name: 'Middlewares' })
    const row = within(table).getByRole('row', { name: /Auth/ })
    expect(within(row).getByText('Basic auth')).toBeInTheDocument()
    expect(within(row).getByText('1')).toBeInTheDocument()
    expect(within(within(table).getByRole('row', { name: /Slow down/ })).getByText('0')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'New middleware' })).toHaveAttribute('href', '/middlewares/new')
  })

  it('filters by name or by type', async () => {
    const { user } = renderApp('/middlewares', {
      'GET /api/middlewares': { body: [auth, { id: 'm2', name: 'Slow down', type: 'rateLimit', config: {} }] },
    })
    const table = await screen.findByRole('table', { name: 'Middlewares' })
    const filter = screen.getByRole('textbox', { name: 'Filter by name or type' })
    await user.type(filter, 'rate')
    expect(within(table).queryByRole('link', { name: 'Auth' })).not.toBeInTheDocument()
    expect(within(table).getByRole('link', { name: 'Slow down' })).toBeInTheDocument()
    await user.type(filter, 'xyz')
    expect(await screen.findByText('No middleware matches that filter.')).toBeInTheDocument()
  })

  it('invites making the first one', async () => {
    renderApp('/middlewares', { 'GET /api/middlewares': { body: null } })
    expect(await screen.findByText('No middlewares yet. Make one to get started.')).toBeInTheDocument()
  })
})

describe('New middleware', () => {
  it('fills in the example for the chosen type and opens the new middleware', async () => {
    const { user, server, router } = renderApp('/middlewares/new', {
      'POST /api/middlewares': { body: { id: 'm9', name: 'Slow down' } },
      'GET /api/middlewares/m9': {
        body: { id: 'm9', name: 'Slow down', type: 'rateLimit', config: { average: 100, period: '1m', burst: 50 } },
      },
    })
    const form = await screen.findByRole('form', { name: 'New middleware' })
    await user.type(within(form).getByRole('textbox', { name: 'Name' }), 'Slow down')
    await user.click(within(form).getByRole('combobox', { name: 'Type' }))
    await user.click(await screen.findByRole('option', { name: 'Rate limit' }))
    expect(within(form).getByText('Limits how many requests each client can make.')).toBeInTheDocument()
    expect(within(form).getByRole('textbox', { name: 'Configuration' })).toHaveValue(
      JSON.stringify({ average: 100, period: '1m', burst: 50 }, null, 2),
    )
    await user.click(within(form).getByRole('button', { name: 'Create middleware' }))
    await findTitle('Slow down')
    expect(router.state.location.pathname).toBe('/middlewares/m9')
    expect(server.writes()).toEqual([
      {
        method: 'POST',
        path: '/api/middlewares',
        body: { name: 'Slow down', type: 'rateLimit', config: { average: 100, period: '1m', burst: 50 } },
      },
    ])
  })

  it('names every problem at once and lets the person send again once fixed', async () => {
    const { user, server } = renderApp('/middlewares/new', {
      'POST /api/middlewares': { body: { id: 'm9' } },
      'GET /api/middlewares/m9': { body: { id: 'm9', name: 'Strip', type: 'stripPrefix', config: { prefixes: [] } } },
    })
    const form = await screen.findByRole('form', { name: 'New middleware' })
    await user.click(within(form).getByRole('textbox', { name: 'Configuration' }))
    await user.paste('not json')
    await user.click(within(form).getByRole('button', { name: 'Create middleware' }))
    expect(await within(form).findByText('Give it a name.')).toBeInTheDocument()
    expect(within(form).getByText('Choose a type.')).toBeInTheDocument()
    expect(within(form).getByText(/This is not valid JSON/)).toBeInTheDocument()
    expect(server.writes()).toEqual([])

    await user.type(within(form).getByRole('textbox', { name: 'Name' }), 'Strip')
    await user.click(within(form).getByRole('combobox', { name: 'Type' }))
    await user.click(await screen.findByRole('option', { name: 'Strip prefix' }))
    expect(within(form).getByRole('textbox', { name: 'Configuration' })).toHaveValue('not json')
    await user.click(within(form).getByRole('button', { name: 'Use the example' }))
    await user.click(within(form).getByRole('button', { name: 'Create middleware' }))
    await findTitle('Strip')
    expect(server.writes()[0]?.body).toEqual({ name: 'Strip', type: 'stripPrefix', config: { prefixes: ['/api'] } })
  })
})

describe('Edit middleware', () => {
  it('saves a change', async () => {
    const { user, server } = renderApp('/middlewares/m1', { 'PUT /api/middlewares/m1': { body: {} } })
    const form = await screen.findByRole('form', { name: 'Middleware' })
    const name = within(form).getByRole('textbox', { name: 'Name' })
    expect(name).toHaveValue('Auth')
    await user.clear(name)
    await user.type(name, 'Login')
    await user.click(within(form).getByRole('button', { name: 'Save middleware' }))
    expect(await screen.findByText('Login saved')).toBeInTheDocument()
    expect(server.writes()).toEqual([
      { method: 'PUT', path: '/api/middlewares/m1', body: { name: 'Login', type: 'basicAuth', config: { users: [] } } },
    ])
  })

  it('keeps a type this screen does not know so it survives a save', async () => {
    renderApp('/middlewares/m1', {
      'GET /api/middlewares/m1': { body: { id: 'm1', name: 'Odd', type: 'someFutureType', config: {} } },
    })
    const form = await screen.findByRole('form', { name: 'Middleware' })
    expect(within(form).getByRole('combobox', { name: 'Type' })).toHaveTextContent('someFutureType')
  })

  it('says why a middleware in use cannot be deleted', async () => {
    const { user } = renderApp('/middlewares/m1', {
      'DELETE /api/middlewares/m1': { status: 409, body: { message: 'Auth is still used by app1.example.test' } },
    })
    await user.click(await screen.findByRole('button', { name: 'Delete' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Delete Auth?' })
    await user.click(within(dialog).getByRole('button', { name: 'Delete middleware' }))
    expect(await within(dialog).findByText('Auth is still used by app1.example.test')).toBeInTheDocument()
  })

  it('deletes, goes back to the list and never asks for the deleted one again', async () => {
    const { user, router, server } = renderApp('/middlewares/m1', { 'DELETE /api/middlewares/m1': { body: {} } })
    await user.click(await screen.findByRole('button', { name: 'Delete' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Delete Auth?' })
    await user.click(within(dialog).getByRole('button', { name: 'Delete middleware' }))
    await findTitle('Middlewares')
    expect(router.state.location.pathname).toBe('/middlewares')
    expect(screen.getByText('Auth deleted')).toBeInTheDocument()
    expect(server.sinceFirstWrite()).not.toContain('GET /api/middlewares/m1')
  })

  it('shows a warning about this middleware from the proxy', async () => {
    renderApp('/middlewares/m1', {
      'GET /api/traefik-config/status': {
        body: { status: 'ok', message: '', warnings: [{ code: 'x', message: 'Unknown plugin', middleware: 'm1' }], pangolin_mtls: [] },
      },
    })
    expect(await screen.findByText('Unknown plugin')).toBeInTheDocument()
  })
})
