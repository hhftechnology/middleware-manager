import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { act, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'

import { SIGNED_OUT_EVENT } from '@/api/client'
import { fakeServer, type Route } from '@/test/server'

import { AuthGate } from './AuthGate'

const signedOut = { body: { required: true, authenticated: false } }
const signedIn = { body: { required: true, authenticated: true } }

function renderGate(routes: Record<string, Route>) {
  const server = fakeServer(routes)
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
  render(
    <QueryClientProvider client={client}>
      <AuthGate>
        <p>The app</p>
      </AuthGate>
    </QueryClientProvider>,
  )
  return { server, user: userEvent.setup() }
}

describe('AuthGate', () => {
  it('shows the app when no admin token is set', async () => {
    renderGate({ 'GET /api/auth/session': { body: { required: false, authenticated: false } } })
    expect(await screen.findByText('The app')).toBeInTheDocument()
  })

  it('shows the app when the session cannot be read', async () => {
    renderGate({ 'GET /api/auth/session': { status: 500, body: { message: 'boom' } } })
    expect(await screen.findByText('The app')).toBeInTheDocument()
  })

  it('asks for the admin token, says why a wrong one fails, and opens the app on the right one', async () => {
    const { server, user } = renderGate({
      'GET /api/auth/session': signedOut,
      'POST /api/auth/login': (body) =>
        (body as { token: string }).token === 'right-token-0123456789'
          ? signedIn
          : { status: 401, body: { code: 'unauthorized', message: 'That admin token is not right.' } },
    })
    expect(await screen.findByRole('heading', { level: 1, name: 'Sign in to Middleware Manager' })).toBeInTheDocument()
    expect(screen.queryByText('The app')).not.toBeInTheDocument()
    const field = screen.getByLabelText('Admin token')
    const submit = screen.getByRole('button', { name: 'Sign in' })
    expect(submit).toBeDisabled()

    await user.type(field, 'wrong-token')
    await user.click(submit)
    expect(await screen.findByText('That admin token is not right.')).toBeInTheDocument()

    await user.clear(field)
    await user.type(field, ' right-token-0123456789 ')
    await user.click(submit)
    expect(await screen.findByText('The app')).toBeInTheDocument()
    expect(server.writes().at(-1)).toEqual({
      method: 'POST',
      path: '/api/auth/login',
      body: { token: 'right-token-0123456789' },
    })
  })

  it('asks again when the server says the session has ended', async () => {
    const { server } = renderGate({ 'GET /api/auth/session': signedIn })
    expect(await screen.findByText('The app')).toBeInTheDocument()
    server.set('GET /api/auth/session', signedOut)
    act(() => {
      window.dispatchEvent(new Event(SIGNED_OUT_EVENT))
    })
    expect(await screen.findByRole('heading', { name: 'Sign in to Middleware Manager' })).toBeInTheDocument()
  })
})
