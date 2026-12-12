import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createMemoryRouter, RouterProvider } from 'react-router'

import { appRoutes } from '@/app/router'
import { Toast } from '@/design-system/components/Toast'

import { baseRoutes } from './api'
import { fakeServer, type Route } from './server'

/**
 * Renders the whole app at `path` against a fake server: the base routes,
 * with `routes` laid over them. Returns the server, the router and a user to
 * drive the page with.
 */
export function renderApp(path: string, routes: Record<string, Route> = {}) {
  const server = fakeServer({ ...baseRoutes(), ...routes })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity }, mutations: { retry: false } },
  })
  const router = createMemoryRouter(appRoutes, { initialEntries: [path] })
  const user = userEvent.setup()
  render(
    <QueryClientProvider client={client}>
      <Toast.Provider>
        <RouterProvider router={router} />
      </Toast.Provider>
    </QueryClientProvider>,
  )
  return { server, router, user, client }
}

/** The main heading of the screen, once it has loaded. */
export function findTitle(name: string) {
  return screen.findByRole('heading', { level: 1, name })
}
