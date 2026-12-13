import { createBrowserRouter, Navigate, type RouteObject } from 'react-router'

import { Shell } from './Shell'

function StartingUp() {
  return null
}

/**
 * One loader per screen. Vite turns each import into its own file, which
 * the browser fetches the first time that screen opens.
 */
const screens = {
  dashboard: () => import('@/screens/dashboard/DashboardScreen').then((m) => ({ Component: m.DashboardScreen })),
  resources: () => import('@/screens/resources/ResourcesScreen').then((m) => ({ Component: m.ResourcesScreen })),
  resource: () => import('@/screens/resource/ResourceScreen').then((m) => ({ Component: m.ResourceScreen })),
  middlewares: () => import('@/screens/middlewares/MiddlewaresScreen').then((m) => ({ Component: m.MiddlewaresScreen })),
  middlewareEdit: () =>
    import('@/screens/middlewares/MiddlewareEditScreen').then((m) => ({ Component: m.MiddlewareEditScreen })),
  services: () => import('@/screens/services/ServicesScreen').then((m) => ({ Component: m.ServicesScreen })),
  serviceEdit: () => import('@/screens/services/ServiceEditScreen').then((m) => ({ Component: m.ServiceEditScreen })),
  plugins: () => import('@/screens/plugins/PluginsScreen').then((m) => ({ Component: m.PluginsScreen })),
  security: () => import('@/screens/security/SecurityScreen').then((m) => ({ Component: m.SecurityScreen })),
  traefik: () => import('@/screens/traefik/TraefikScreen').then((m) => ({ Component: m.TraefikScreen })),
  settings: () => import('@/screens/settings/SettingsScreen').then((m) => ({ Component: m.SettingsScreen })),
  notFound: () => import('@/screens/NotFoundScreen').then((m) => ({ Component: m.NotFoundScreen })),
} satisfies Record<string, NonNullable<RouteObject['lazy']>>

/**
 * Real paths, not hash routes: the server answers every unknown path with
 * the app, so a deep link or a reload lands on the same screen.
 */
export const appRoutes: RouteObject[] = [
  {
    element: <Shell />,
    // Shown, empty, for the moment the first screen's file is loading.
    HydrateFallback: StartingUp,
    children: [
      { index: true, lazy: screens.dashboard },
      { path: 'resources', lazy: screens.resources },
      { path: 'resources/:id', element: <Navigate to="middlewares" replace /> },
      { path: 'resources/:id/:tab', lazy: screens.resource },
      { path: 'middlewares', lazy: screens.middlewares },
      { path: 'middlewares/new', lazy: screens.middlewareEdit },
      { path: 'middlewares/:id', lazy: screens.middlewareEdit },
      { path: 'services', lazy: screens.services },
      { path: 'services/new', lazy: screens.serviceEdit },
      { path: 'services/:id', lazy: screens.serviceEdit },
      { path: 'plugins', element: <Navigate to="/plugins/installed" replace /> },
      { path: 'plugins/:tab', lazy: screens.plugins },
      { path: 'security', element: <Navigate to="/security/tls" replace /> },
      { path: 'security/:tab', lazy: screens.security },
      { path: 'traefik', element: <Navigate to="/traefik/routers" replace /> },
      { path: 'traefik/:tab', lazy: screens.traefik },
      { path: 'settings', lazy: screens.settings },
      { path: '*', lazy: screens.notFound },
    ],
  },
]

export function createAppRouter() {
  return createBrowserRouter(appRoutes)
}
