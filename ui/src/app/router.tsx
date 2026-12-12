import { createBrowserRouter, Navigate, type RouteObject } from 'react-router'

import { MiddlewareEditScreen } from '@/screens/middlewares/MiddlewareEditScreen'
import { MiddlewaresScreen } from '@/screens/middlewares/MiddlewaresScreen'
import { NotFoundScreen } from '@/screens/NotFoundScreen'
import { DashboardScreen } from '@/screens/dashboard/DashboardScreen'
import { PluginsScreen } from '@/screens/plugins/PluginsScreen'
import { ResourceScreen } from '@/screens/resource/ResourceScreen'
import { ResourcesScreen } from '@/screens/resources/ResourcesScreen'
import { SecurityScreen } from '@/screens/security/SecurityScreen'
import { ServiceEditScreen } from '@/screens/services/ServiceEditScreen'
import { ServicesScreen } from '@/screens/services/ServicesScreen'
import { SettingsScreen } from '@/screens/settings/SettingsScreen'
import { TraefikScreen } from '@/screens/traefik/TraefikScreen'

import { Shell } from './Shell'

/**
 * Real paths, not hash routes: the server answers every unknown path with
 * the app, so a deep link or a reload lands on the same screen.
 */
export const appRoutes: RouteObject[] = [
  {
    element: <Shell />,
    children: [
      { index: true, element: <DashboardScreen /> },
      { path: 'resources', element: <ResourcesScreen /> },
      { path: 'resources/:id', element: <Navigate to="middlewares" replace /> },
      { path: 'resources/:id/:tab', element: <ResourceScreen /> },
      { path: 'middlewares', element: <MiddlewaresScreen /> },
      { path: 'middlewares/new', element: <MiddlewareEditScreen /> },
      { path: 'middlewares/:id', element: <MiddlewareEditScreen /> },
      { path: 'services', element: <ServicesScreen /> },
      { path: 'services/new', element: <ServiceEditScreen /> },
      { path: 'services/:id', element: <ServiceEditScreen /> },
      { path: 'plugins', element: <Navigate to="/plugins/installed" replace /> },
      { path: 'plugins/:tab', element: <PluginsScreen /> },
      { path: 'security', element: <Navigate to="/security/tls" replace /> },
      { path: 'security/:tab', element: <SecurityScreen /> },
      { path: 'traefik', element: <Navigate to="/traefik/routers" replace /> },
      { path: 'traefik/:tab', element: <TraefikScreen /> },
      { path: 'settings', element: <SettingsScreen /> },
      { path: '*', element: <NotFoundScreen /> },
    ],
  },
]

export function createAppRouter() {
  return createBrowserRouter(appRoutes)
}
