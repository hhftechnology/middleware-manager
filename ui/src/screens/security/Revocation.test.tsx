import { screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { renderApp } from '@/test/render'

const PATH = '/security/mtls'
const withCA = {
  enabled: true,
  ca_subject: 'CN=Home Lab CA',
  certs_base_path: '/certs',
  has_ca: true,
  client_count: 2,
  ca_expiry: '2031-12-12T00:00:00Z',
}
const laptop = {
  id: 'c1',
  name: 'Laptop',
  subject: 'CN=Laptop',
  expiry: '2030-01-01T00:00:00Z',
  revoked: true,
  downloaded: false,
  created_at: '2026-12-12T00:00:00Z',
}
const phone = { ...laptop, id: 'c2', name: 'Phone' }

function revocation(state: string, message: string, pending: string[] = []) {
  return { body: { state, message, middlewares: 1, failing: [], pending } }
}

describe('Security: revocation read back from Traefik', () => {
  it('shows a revocation as waiting until Traefik has loaded it', async () => {
    renderApp(PATH, {
      'GET /api/mtls/config': { body: withCA },
      'GET /api/mtls/clients': { body: [laptop, phone] },
      'GET /api/mtls/revocation': revocation('pending', 'Traefik has not loaded every revocation yet.', ['c1']),
    })
    const table = await screen.findByRole('table', { name: 'Client certificates' })
    const row = (name: RegExp) => within(table).getByRole('row', { name })
    expect(await within(row(/Laptop/)).findByText('Revoked, waiting for Traefik')).toBeInTheDocument()
    expect(within(row(/Phone/)).getByText('Revoked')).toBeInTheDocument()
    expect(screen.getByText('Traefik has not loaded every revocation yet')).toBeInTheDocument()
  })

  it('says when the mark stays in Middleware Manager only', async () => {
    renderApp(PATH, {
      'GET /api/mtls/config': { body: withCA },
      'GET /api/mtls/clients': { body: [laptop] },
      'GET /api/mtls/revocation': revocation('recorded', 'Traefik keeps accepting revoked certificates.'),
    })
    expect(await screen.findByText('Revoked here only')).toBeInTheDocument()
    expect(screen.getByText('Traefik still accepts revoked certificates')).toBeInTheDocument()
    expect(screen.getByText('Traefik keeps accepting revoked certificates.')).toBeInTheDocument()
  })

  it('says when Traefik could not be asked', async () => {
    renderApp(PATH, {
      'GET /api/mtls/config': { body: withCA },
      'GET /api/mtls/clients': { body: [laptop] },
      'GET /api/mtls/revocation': revocation('unchecked', "Traefik's API could not be read."),
    })
    expect(await screen.findByText('Revoked, not confirmed')).toBeInTheDocument()
    expect(screen.getByText('Traefik could not be asked about revocations')).toBeInTheDocument()
  })

  it('shows nothing more once Traefik refuses every revoked certificate', async () => {
    const { server } = renderApp(PATH, {
      'GET /api/mtls/config': { body: withCA },
      'GET /api/mtls/clients': { body: [laptop] },
    })
    expect(await screen.findByText('Revoked')).toBeInTheDocument()
    expect(screen.queryByText(/Traefik has not loaded/)).not.toBeInTheDocument()
    expect(server.writes()).toEqual([])
  })
  it('reports a deleted certificate Traefik has not refused yet, though no listed one is revoked', async () => {
    renderApp(PATH, {
      'GET /api/mtls/config': { body: withCA },
      'GET /api/mtls/clients': { body: [{ ...laptop, revoked: false }] },
      'GET /api/mtls/revocation': revocation('pending', 'Traefik has not loaded every revocation yet.'),
    })
    expect(await screen.findByText('Traefik has not loaded every revocation yet')).toBeInTheDocument()
  })

  it('says a deleted certificate keeps working when Traefik does not check revocations', async () => {
    const { user } = renderApp(PATH, {
      'GET /api/mtls/config': { body: withCA },
      'GET /api/mtls/clients': { body: [{ ...laptop, revoked: false }] },
    })
    await user.click(await screen.findByRole('button', { name: 'More actions for Laptop' }))
    await user.click(await screen.findByRole('menuitem', { name: 'Delete' }))
    expect(await screen.findByText(/Traefik keeps accepting a copy still in use/)).toBeInTheDocument()
  })

  it('offers to check again when the revocations cannot be read', async () => {
    let calls = 0
    const { user } = renderApp(PATH, {
      'GET /api/mtls/config': { body: withCA },
      'GET /api/mtls/clients': { body: [laptop] },
      'GET /api/mtls/revocation': () => {
        calls += 1
        return calls === 1
          ? { status: 500, body: { message: 'boom' } }
          : revocation('recorded', 'Traefik keeps accepting revoked certificates.')
      },
    })
    expect(await screen.findByText('Middleware Manager could not check the revocations')).toBeInTheDocument()
    // Without an answer, the row does not claim that Traefik refuses it.
    expect(screen.getByText('Revoked, not confirmed')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Check again' }))
    expect(await screen.findByText('Traefik still accepts revoked certificates')).toBeInTheDocument()
    expect(screen.queryByText('Middleware Manager could not check the revocations')).not.toBeInTheDocument()
  })

  it('asks for a sign-in when the revocation check needs the admin token', async () => {
    renderApp(PATH, {
      'GET /api/mtls/config': { body: withCA },
      'GET /api/mtls/clients': { body: [laptop] },
      'GET /api/mtls/revocation': { status: 403, body: { message: 'need an admin token' } },
    })
    expect(await screen.findByText('Sign in to check the revocations')).toBeInTheDocument()
    expect(screen.queryByText('Middleware Manager could not check the revocations')).not.toBeInTheDocument()
  })
})
