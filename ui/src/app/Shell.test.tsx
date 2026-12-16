import { screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { findTitle, renderApp } from '@/test/render'

import { isCurrent } from './routes'
import { createQueryClient, shouldRetry } from './queryClient'
import { ApiError } from '@/api/client'

describe('Shell', () => {
  it('moves between screens from the rail and marks the current one', async () => {
    const { user, router } = renderApp('/')
    await findTitle('Dashboard')
    const nav = screen.getAllByRole('navigation', { name: 'Main' })[0]
    if (!nav) throw new Error('no rail')
    await user.click(screen.getAllByRole('link', { name: 'Settings' })[0] as HTMLElement)
    await findTitle('Settings')
    expect(router.state.location.pathname).toBe('/settings')
    expect(screen.getAllByRole('link', { name: 'Settings' })[0]).toHaveAttribute('aria-current', 'page')
  })

  it('switches to dark mode and remembers it', async () => {
    const { user } = renderApp('/')
    await findTitle('Dashboard')
    await user.click(screen.getAllByRole('button', { name: 'Dark mode' })[0] as HTMLElement)
    expect(document.documentElement).toHaveClass('dark')
    expect(localStorage.getItem('mm-theme')).toBe('dark')
    await user.click(screen.getAllByRole('button', { name: 'Light mode' })[0] as HTMLElement)
    expect(document.documentElement).not.toHaveClass('dark')
  })

  it('starts in the saved theme', async () => {
    localStorage.setItem('mm-theme', 'dark')
    renderApp('/')
    await findTitle('Dashboard')
    expect(document.documentElement).toHaveClass('dark')
  })

  it('shows the brand beside the open rail and only the mark once it collapses', async () => {
    const { user } = renderApp('/')
    await findTitle('Dashboard')
    const rail = screen.getAllByRole('navigation', { name: 'Main' })[0] as HTMLElement
    expect(within(rail).getByText('middleware-manager')).toBeInTheDocument()
    expect(within(rail).getByRole('link', { name: 'middleware-manager dashboard' })).toHaveAttribute('href', '/')
    await user.click(within(rail).getByRole('button', { name: 'Collapse' }))
    expect(within(rail).queryByText('middleware-manager')).not.toBeInTheDocument()
    expect(within(rail).getByRole('link', { name: 'middleware-manager dashboard' })).toBeInTheDocument()
    await user.click(within(rail).getByRole('button', { name: 'Expand' }))
    expect(within(rail).getByText('middleware-manager')).toBeInTheDocument()
  })

  it.each([
    ['Documentation', 'https://forum.hhf.technology/c/docs/middleware-manager-docs/111'],
    ['Source on GitHub', 'https://github.com/hhftechnology/middleware-manager'],
    ['Community forum', 'https://forum.hhf.technology'],
  ])('links to %s in a new tab from the rail', async (label, href) => {
    renderApp('/')
    await findTitle('Dashboard')
    const rail = screen.getAllByRole('navigation', { name: 'Main' })[0] as HTMLElement
    const link = within(rail).getByRole('link', { name: `${label} (opens in new tab)` })
    expect(link).toHaveAttribute('href', href)
    expect(link).toHaveAttribute('target', '_blank')
    expect(link).toHaveAttribute('rel', 'noopener noreferrer')
  })

  it('has a page for an unknown address', async () => {
    renderApp('/no/such/page')
    await findTitle('Page not found')
    expect(screen.getByRole('link', { name: 'Go to the dashboard' })).toHaveAttribute('href', '/')
  })

  it.each([
    ['/plugins', '/plugins/installed'],
    ['/security', '/security/tls'],
    ['/traefik', '/traefik/routers'],
    ['/resources/app1-router', '/resources/app1-router/middlewares'],
  ])('sends %s on to %s', async (from, to) => {
    const { router } = renderApp(from)
    await screen.findAllByRole('heading', { level: 1 })
    expect(router.state.location.pathname).toBe(to)
  })
})

describe('isCurrent', () => {
  it.each([
    ['/', '/', true],
    ['/', '/resources', false],
    ['/resources', '/resources', true],
    ['/resources', '/resources/a/middlewares', true],
    ['/resources', '/resourcesx', false],
  ])('%s on %s is %s', (route, path, want) => {
    expect(isCurrent(route, path)).toBe(want)
  })
})

describe('retries', () => {
  it.each([
    { name: 'a dropped connection once', count: 0, error: new ApiError('x', 0, 'network'), want: true },
    { name: 'a server error once', count: 0, error: new ApiError('x', 503, 'error'), want: true },
    { name: 'never a second time', count: 1, error: new ApiError('x', 503, 'error'), want: false },
    { name: 'never a 4xx', count: 0, error: new ApiError('x', 404, 'error'), want: false },
    { name: 'never something else', count: 0, error: new Error('x'), want: false },
  ])('retries $name: $want', ({ count, error, want }) => {
    expect(shouldRetry(count, error)).toBe(want)
  })

  it('builds the client with that rule', () => {
    expect(createQueryClient().getDefaultOptions().queries?.retry).toBe(shouldRetry)
  })
})
