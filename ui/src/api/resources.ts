import { z } from 'zod'

import { anyBody, request } from './client'

export const resourceSchema = z.object({
  id: z.string(),
  pangolin_router_id: z.string(),
  host: z.string(),
  service_id: z.string(),
  org_id: z.string(),
  site_id: z.string(),
  status: z.string(),
  source_type: z.string(),
  entrypoints: z.string(),
  tls_domains: z.string(),
  tcp_enabled: z.boolean(),
  tcp_entrypoints: z.string(),
  tcp_sni_rule: z.string(),
  custom_headers: z.string(),
  router_priority: z.number(),
  middlewares: z.string(),
  mtls_enabled: z.boolean(),
  mtls_rules: z.string(),
  mtls_request_headers: z.string(),
  mtls_reject_message: z.string(),
  mtls_reject_code: z.number(),
  mtls_refresh_interval: z.string(),
  mtls_external_data: z.string(),
  tls_hardening_enabled: z.boolean(),
  secure_headers_enabled: z.boolean(),
  /** The Pangolin browser gateway this router belongs to, or empty. A server before 5.1.1 sends none. */
  group_key: z.string().default(''),
  group_kind: z.string().default(''),
  group_role: z.string().default(''),
})
export type Resource = z.infer<typeof resourceSchema>

const gatewayRouterSchema = z.object({
  resource_id: z.string(),
  router: z.string(),
  role: z.string(),
  reason: z.string().optional(),
})
export const gatewayChangeSchema = z.object({
  gateway_id: z.number(),
  middleware_id: z.string(),
  dry_run: z.boolean(),
  changed: z.array(gatewayRouterSchema),
  skipped: z.array(gatewayRouterSchema),
})
export type GatewayChange = z.infer<typeof gatewayChangeSchema>

const gateway = (id: number) => `/api/browser-gateways/${encodeURIComponent(String(id))}/middlewares`

/** Every router of one Pangolin browser gateway at once. A dry run changes nothing and says what would change. */
export const gatewaysApi = {
  assignMiddleware: (id: number, middlewareId: string, priority: number, dryRun = false) =>
    request('POST', `${gateway(id)}${dryRun ? '?dry_run=true' : ''}`, gatewayChangeSchema, {
      body: { middleware_id: middlewareId, priority },
    }),
  removeMiddleware: (id: number, middlewareId: string, dryRun = false) =>
    request('DELETE', `${gateway(id)}/${encodeURIComponent(middlewareId)}${dryRun ? '?dry_run=true' : ''}`, gatewayChangeSchema),
}

export const externalMiddlewareSchema = z.object({
  middleware_name: z.string(),
  priority: z.number(),
  provider: z.string(),
})
export type ExternalMiddleware = z.infer<typeof externalMiddlewareSchema>

const bulkDeleteSchema = z.object({ deleted: z.number(), ids: z.array(z.string()).nullable() })

export type ResourceStatusFilter = 'active' | 'disabled' | 'all'

const base = (id: string) => `/api/resources/${encodeURIComponent(id)}`

export const resourcesApi = {
  list: (status: ResourceStatusFilter = 'all') =>
    request('GET', `/api/resources?status=${status}`, z.array(resourceSchema).nullable()).then((r) => r ?? []),
  get: (id: string) => request('GET', base(id), resourceSchema),
  remove: (id: string) => request('DELETE', base(id), anyBody),
  removeDisabled: (ids: string[]) =>
    request('POST', '/api/resources/bulk-delete-disabled', bulkDeleteSchema, { body: { ids } }),

  assignMiddleware: (id: string, middlewareId: string, priority: number) =>
    request('POST', `${base(id)}/middlewares`, anyBody, { body: { middleware_id: middlewareId, priority } }),
  removeMiddleware: (id: string, middlewareId: string) =>
    request('DELETE', `${base(id)}/middlewares/${encodeURIComponent(middlewareId)}`, anyBody),

  externalMiddlewares: (id: string) =>
    request('GET', `${base(id)}/external-middlewares`, z.array(externalMiddlewareSchema).nullable()).then(
      (r) => r ?? [],
    ),
  assignExternal: (id: string, name: string, priority: number, provider: string) =>
    request('POST', `${base(id)}/external-middlewares`, anyBody, {
      body: { middleware_name: name, priority, provider },
    }),
  removeExternal: (id: string, name: string) =>
    request('DELETE', `${base(id)}/external-middlewares/${encodeURIComponent(name)}`, anyBody),

  setHeaders: (id: string, headers: Record<string, string>) =>
    request('PUT', `${base(id)}/config/headers`, anyBody, { body: { custom_headers: headers } }),
  setPriority: (id: string, priority: number) =>
    request('PUT', `${base(id)}/config/priority`, anyBody, { body: { router_priority: priority } }),
  setMTLS: (id: string, enabled: boolean) =>
    request('PUT', `${base(id)}/config/mtls`, anyBody, { body: { mtls_enabled: enabled } }),
  setMTLSWhitelist: (id: string, config: MTLSWhitelistInput) =>
    request('PUT', `${base(id)}/config/mtlswhitelist`, anyBody, { body: config }),
  setTLSHardening: (id: string, enabled: boolean) =>
    request('PUT', `${base(id)}/config/tls-hardening`, anyBody, { body: { enabled } }),
  setSecureHeaders: (id: string, enabled: boolean) =>
    request('PUT', `${base(id)}/config/secure-headers`, anyBody, { body: { enabled } }),
}

export interface MTLSWhitelistInput {
  rules: unknown[]
  request_headers: Record<string, string>
  reject_message: string
  reject_code: number
  refresh_interval: string
  external_data: Record<string, unknown>
}
