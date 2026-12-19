import type { ResourceStatusFilter } from './resources'

/**
 * Every cache key in one place, as tuples that nest: invalidating
 * `keys.resources.all` refreshes every list and every single resource.
 */
export const keys = {
  session: ['session'] as const,
  resources: {
    all: ['resources'] as const,
    list: (status: ResourceStatusFilter) => ['resources', 'list', status] as const,
    one: (id: string) => ['resources', 'one', id] as const,
    external: (id: string) => ['resources', 'external', id] as const,
    service: (id: string) => ['resources', 'service', id] as const,
  },
  middlewares: { all: ['middlewares'] as const, one: (id: string) => ['middlewares', id] as const },
  services: { all: ['services'] as const, one: (id: string) => ['services', id] as const },
  plugins: {
    all: ['plugins'] as const,
    installed: ['plugins', 'installed'] as const,
    catalogue: ['plugins', 'catalogue'] as const,
    configPath: ['plugins', 'config-path'] as const,
    updates: ['plugins', 'updates'] as const,
  },
  security: { config: ['security'] as const },
  mtls: {
    all: ['mtls'] as const,
    config: ['mtls', 'config'] as const,
    clients: ['mtls', 'clients'] as const,
    plugin: ['mtls', 'plugin'] as const,
    revocation: ['mtls', 'revocation'] as const,
    whitelist: ['mtls', 'whitelist'] as const,
  },
  datasource: { all: ['datasource'] as const },
  traefik: {
    all: ['traefik'] as const,
    part: (part: string) => ['traefik', part] as const,
  },
  system: { version: ['version'] as const, proxyStatus: ['proxy-status'] as const },
}
