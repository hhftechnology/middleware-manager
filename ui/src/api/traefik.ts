import { z } from 'zod'

import { request } from './client'

const counts = z.object({ total: z.number(), warnings: z.number(), errors: z.number() })
const section = z.object({ routers: counts, services: counts, middlewares: counts })

export const overviewSchema = z.object({
  http: section,
  tcp: section,
  udp: section,
  features: z
    .object({ tracing: z.string().optional(), metrics: z.string().optional(), accessLog: z.boolean().optional() })
    .nullish(),
  providers: z.array(z.string()).nullish(),
})
export type TraefikOverview = z.infer<typeof overviewSchema>

/** Traefik always reports a status today; a list without one still shows, marked as not reported. */
export const routerSchema = z.object({
  name: z.string(),
  provider: z.string(),
  status: z.string().optional(),
  rule: z.string().optional(),
  service: z.string().optional(),
  priority: z.number().optional(),
  entryPoints: z.array(z.string()).nullish(),
  middlewares: z.array(z.string()).nullish(),
  tls: z.object({ certResolver: z.string().optional() }).passthrough().nullish(),
})
export type TraefikRouter = z.infer<typeof routerSchema>

export const serviceSchema = z
  .object({ name: z.string(), provider: z.string(), status: z.string().optional(), type: z.string().optional() })
  .passthrough()
export type TraefikService = z.infer<typeof serviceSchema>

export const middlewareSchema = z.object({
  name: z.string(),
  provider: z.string(),
  status: z.string().optional(),
  type: z.string().optional(),
})
export type TraefikMiddleware = z.infer<typeof middlewareSchema>

export const entrypointSchema = z.object({ name: z.string(), address: z.string() })
export type TraefikEntrypoint = z.infer<typeof entrypointSchema>

const versionSchema = z.object({ version: z.string(), codename: z.string().optional() })

const list = <T>(path: string, item: z.ZodType<T>) =>
  request('GET', path, z.array(item).nullable()).then((r) => r ?? [])

export const traefikApi = {
  overview: () => request('GET', '/api/traefik/overview', overviewSchema),
  version: () => request('GET', '/api/traefik/version', versionSchema),
  routers: () => list('/api/traefik/routers', routerSchema),
  services: () => list('/api/traefik/services', serviceSchema),
  middlewares: () => list('/api/traefik/middlewares', middlewareSchema),
  entrypoints: () => list('/api/traefik/entrypoints', entrypointSchema),
}
