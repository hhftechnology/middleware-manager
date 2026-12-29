import { screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { makeResource } from '@/test/fixtures'
import { findTitle, renderApp } from '@/test/render'

const gone = makeResource({ id: 'old-router', host: 'old.example.test', status: 'disabled' })

/** A router of browser gateway 17, as the resource list reports it. */
function gatewayRow(role: string, status: string) {
  return makeResource({
    id: `gw17-${role}`,
    pangolin_router_id: `bg-r17-${role}-router-auth`,
    host: 'gw17.example.test',
    status,
    group_key: 'pangolin:browser-gateway:17',
    group_kind: 'browser_gateway',
    group_role: role,
    middlewares: role === 'ui' ? 'crowdsec:Crowdsec:200' : '',
  })
}

describe('Resources', () => {
  it('lists the active resources with what protects them', async () => {
    renderApp('/resources')
    await findTitle('Resources')
    const table = await screen.findByRole('table', { name: 'Resources' })
    expect(within(table).getByRole('link', { name: 'app1.example.test' })).toHaveAttribute(
      'href',
      '/resources/app1-router/middlewares',
    )
    expect(within(table).getByRole('link', { name: 'app2.example.test' })).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Delete disabled' })).not.toBeInTheDocument()
  })

  it('filters by host as you type and says when nothing matches', async () => {
    const { user } = renderApp('/resources')
    const table = await screen.findByRole('table', { name: 'Resources' })
    const filter = screen.getByRole('searchbox', { name: 'Filter by host or router' })
    await user.type(filter, 'app2')
    expect(within(table).queryByRole('link', { name: 'app1.example.test' })).not.toBeInTheDocument()
    expect(within(table).getByRole('link', { name: 'app2.example.test' })).toBeInTheDocument()
    await user.clear(filter)
    await user.type(filter, 'nothing-here')
    expect(await screen.findByText('No resource matches that filter.')).toBeInTheDocument()
  })

  it('switches between active, disabled and all and keeps it in the address', async () => {
    const { user, router } = renderApp('/resources', {
      'GET /api/resources?status=disabled': { body: [gone] },
    })
    await screen.findByRole('table', { name: 'Resources' })
    await user.click(screen.getByRole('radio', { name: 'Disabled' }))
    expect(await screen.findByRole('link', { name: 'old.example.test' })).toBeInTheDocument()
    expect(router.state.location.search).toBe('?status=disabled')
    await user.click(screen.getByRole('radio', { name: 'Active' }))
    expect(await screen.findByRole('link', { name: 'app1.example.test' })).toBeInTheDocument()
    expect(router.state.location.search).toBe('')
  })

  it('sorts by a column header and says which way', async () => {
    const { user } = renderApp('/resources')
    const table = await screen.findByRole('table', { name: 'Resources' })
    const hosts = () => within(table).getAllByRole('link').map((link) => link.textContent)
    expect(hosts()).toEqual(['app1.example.test', 'app2.example.test'])
    await user.click(within(table).getByRole('button', { name: 'Sort by Host' }))
    await user.click(within(table).getByRole('button', { name: 'Sorted by Host, ascending' }))
    expect(hosts()).toEqual(['app2.example.test', 'app1.example.test'])
    expect(within(table).getByRole('columnheader', { name: 'Host' })).toHaveAttribute('aria-sort', 'descending')
    expect(within(table).queryByRole('button', { name: 'Sort by Protection' })).not.toBeInTheDocument()
  })

  it('says when Pangolin has nothing to list', async () => {
    renderApp('/resources', { 'GET /api/resources?status=active': { body: null } })
    expect(await screen.findByText('Pangolin has no resources here yet.')).toBeInTheDocument()
  })

  it('deletes the disabled resources after asking', async () => {
    const { user, server } = renderApp('/resources', {
      'GET /api/resources?status=disabled': { body: [gone] },
      'POST /api/resources/bulk-delete-disabled': { body: { deleted: 1, ids: ['old-router'] } },
    })
    await user.click(await screen.findByRole('button', { name: 'Delete disabled' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Delete 1 disabled resource?' })
    server.set('GET /api/resources?status=disabled', { body: [] })
    await user.click(within(dialog).getByRole('button', { name: 'Delete disabled resources' }))
    expect(await screen.findByText('Deleted 1 disabled resource')).toBeInTheDocument()
    expect(server.writes()).toEqual([
      { method: 'POST', path: '/api/resources/bulk-delete-disabled', body: { ids: ['old-router'] } },
    ])
    expect(screen.queryByRole('button', { name: 'Delete disabled' })).not.toBeInTheDocument()
  })

  it('keeps the dialog open with the reason when the delete fails', async () => {
    const { user } = renderApp('/resources', {
      'GET /api/resources?status=disabled': { body: [gone, { ...gone, id: 'older' }] },
      'POST /api/resources/bulk-delete-disabled': { status: 500, body: { message: 'Database is locked' } },
    })
    await user.click(await screen.findByRole('button', { name: 'Delete disabled' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Delete 2 disabled resources?' })
    await user.click(within(dialog).getByRole('button', { name: 'Delete disabled resources' }))
    expect(await within(dialog).findByText('Database is locked')).toBeInTheDocument()
  })

  // Review finding 9: a gateway in maintenance mode has its usual routers
  // disabled until Pangolin brings them back. Deleting disabled resources
  // leaves those, and their middlewares, alone and says so.
  it('keeps the routers of a gateway in maintenance mode out of the delete', async () => {
    const maintenance = gatewayRow('maintenance', 'active')
    const dormant = [gatewayRow('ui', 'disabled'), gatewayRow('ssh', 'disabled')]
    const { user, server } = renderApp('/resources', {
      'GET /api/resources?status=active': { body: [makeResource({ id: 'app1-router', host: 'app1.example.test' }), maintenance] },
      'GET /api/resources?status=disabled': { body: [gone, ...dormant] },
      'POST /api/resources/bulk-delete-disabled': { body: { deleted: 1, ids: ['old-router'], kept_dormant: [] } },
    })
    await user.click(await screen.findByRole('button', { name: 'Delete disabled' }))
    const dialog = await screen.findByRole('alertdialog', { name: 'Delete 1 disabled resource?' })
    expect(
      within(dialog).getByText(/2 disabled routers belong to a browser gateway in maintenance mode and are kept/),
    ).toBeInTheDocument()
    await user.click(within(dialog).getByRole('button', { name: 'Delete disabled resources' }))
    expect(await screen.findByText('Deleted 1 disabled resource')).toBeInTheDocument()
    expect(server.writes()).toEqual([
      { method: 'POST', path: '/api/resources/bulk-delete-disabled', body: { ids: ['old-router'] } },
    ])
  })

  it('offers no bulk delete when the only disabled routers are a gateway in maintenance mode', async () => {
    renderApp('/resources', {
      'GET /api/resources?status=active': { body: [gatewayRow('maintenance', 'active')] },
      'GET /api/resources?status=disabled': { body: [gatewayRow('ui', 'disabled')] },
    })
    await screen.findByRole('table', { name: 'Resources' })
    expect(screen.queryByRole('button', { name: 'Delete disabled' })).not.toBeInTheDocument()
  })
})
