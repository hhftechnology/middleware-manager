import { z } from 'zod'

import { request } from './client'

const versionSchema = z.object({ version: z.string(), commit: z.string(), built_at: z.string() })

const warningSchema = z.object({
  code: z.string(),
  message: z.string(),
  resource_id: z.string().optional(),
  router: z.string().optional(),
  middleware: z.string().optional(),
})
export type ProxyWarning = z.infer<typeof warningSchema>

const entrypointMiddlewareSchema = z.object({
  ref: z.string(),
  kind: z.string(),
  /** enabled, missing, error, or unknown when only the static file was read. */
  status: z.string(),
  /**
   * unchecked when Traefik enabled a plugin or ForwardAuth: it loaded, but
   * whether it reaches the service it calls, such as CrowdSec's LAPI, is not known.
   */
  backend: z.string().optional(),
})
export type EntrypointMiddleware = z.infer<typeof entrypointMiddlewareSchema>

const entrypointProblemSchema = z.object({
  code: z.string(),
  entrypoint: z.string(),
  middleware: z.string(),
  message: z.string(),
})
export type EntrypointProblem = z.infer<typeof entrypointProblemSchema>

const entrypointStatusSchema = z.object({
  /** traefik_api, static_file or none. */
  source: z.string(),
  entrypoints: z.array(z.object({ name: z.string(), middlewares: z.array(entrypointMiddlewareSchema) })),
  problems: z.array(entrypointProblemSchema),
})
export type EntrypointStatus = z.infer<typeof entrypointStatusSchema>

const statusSchema = z.object({
  status: z.string(),
  message: z.string(),
  warnings: z.array(warningSchema),
  /** Resources Pangolin's own mutual TLS covers, whose TLS settings are never changed here. */
  pangolin_mtls: z.array(z.string()),
  /** What Traefik's entry points add to every router on them. An older server sends none. */
  entrypoints: entrypointStatusSchema.default({ source: 'none', entrypoints: [], problems: [] }),
})

export const systemApi = {
  version: () => request('GET', '/api/version', versionSchema),
  proxyStatus: () => request('GET', '/api/traefik-config/status', statusSchema),
}
