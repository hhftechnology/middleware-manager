import { screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { makeService } from '@/test/fixtures'
import { findTitle, renderApp } from '@/test/render'

const fromPangolin = makeService({ id: 'svc-p', name: 'app1-service', source_type: 'pangolin', type: 'loadBalancer' })

describe('Services list', () => {
  it('tells services made here from those Pangolin keeps', async () => {
    renderApp('/services', { 'GET /api/services': { body: [makeService(), fromPangolin] } })
    await findTitle('Services')
    const table = await screen.findByRole('table', { name: 'Services' })
    expect(within(within(table).getByRole('row', { name: /backend/ })).getByText('Made here')).toBeInTheDocument()
    expect(
      within(within(table).getByRole('row', { name: /app1-service/ })).getByText('From Pangolin'),
    ).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'New service' })).toHaveAttribute('href', '/services/new')
  })

  it('filters by type and says when nothing matches', async () => {
    const { user } = renderApp('/services')
    await screen.findByRole('table', { name: 'Services' })
    await user.type(screen.getByRole('textbox', { name: 'Filter by name or type' }), 'weighted')
    expect(await screen.findByText('No service matches that filter.')).toBeInTheDocument()
  })

  it('invites making the first one', async () => {
    renderApp('/services', { 'GET /api/services': { body: [] } })
    expect(await screen.findByText('No services yet. Make one to send traffic your own way.')).toBeInTheDocument()
  })
})

describe('Service detail', () => {
  it("shows Pangolin's service read only", async () => {
    renderApp('/services/svc-p', { 'GET /api/services/svc-p': { body: fromPangolin } })
    await findTitle('app1-service')
    expect(screen.getByText('Load balancer, set by Pangolin')).toBeInTheDocument()
    expect(screen.getByRole('region', { name: 'Configuration of app1-service' })).toHaveTextContent('http://app:80')
    expect(screen.queryByRole('form')).not.toBeInTheDocument()
  })

  it('creates a service and opens it', async () => {
    const { user, server, router } = renderApp('/services/new', {
      'POST /api/services': { body: { id: 'svc-9' } },
      'GET /api/services/svc-9': { body: makeService({ id: 'svc-9', name: 'mirror' }) },
    })
    const form = await screen.findByRole('form', { name: 'New service' })
    await user.type(within(form).getByRole('textbox', { name: 'Name' }), 'mirror')
    await user.click(within(form).getByRole('combobox', { name: 'Type' }))
    await user.click(await screen.findByRole('option', { name: 'Load balancer' }))
    await user.click(within(form).getByRole('button', { name: 'Create service' }))
    await findTitle('mirror')
    expect(router.state.location.pathname).toBe('/services/svc-9')
    expect(server.writes()[0]?.body).toMatchObject({ name: 'mirror', type: 'loadBalancer' })
  })

  it('saves a service made here', async () => {
    const { user, server } = renderApp('/services/svc-1', { 'PUT /api/services/svc-1': { body: {} } })
    const form = await screen.findByRole('form', { name: 'Service' })
    await user.click(within(form).getByRole('button', { name: 'Save service' }))
    expect(await screen.findByText('backend saved')).toBeInTheDocument()
    expect(server.writes()).toEqual([
      {
        method: 'PUT',
        path: '/api/services/svc-1',
        body: { name: 'backend', type: 'loadBalancer', config: { servers: [{ url: 'http://app:80' }] } },
      },
    ])
  })

  it('deletes a service, goes back to the list and never asks for it again', async () => {
    const { user, router, server } = renderApp('/services/svc-1', { 'DELETE /api/services/svc-1': { body: {} } })
    await user.click(await screen.findByRole('button', { name: 'Delete' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Delete backend?' })
    await user.click(within(dialog).getByRole('button', { name: 'Delete service' }))
    await findTitle('Services')
    expect(router.state.location.pathname).toBe('/services')
    expect(server.sinceFirstWrite()).not.toContain('GET /api/services/svc-1')
  })
})
