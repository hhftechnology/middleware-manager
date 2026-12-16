import { z } from 'zod'

import { anyBody, request, requestFile } from './client'

export const mtlsConfigSchema = z.object({
  enabled: z.boolean(),
  ca_subject: z.string(),
  certs_base_path: z.string(),
  has_ca: z.boolean(),
  client_count: z.number(),
  ca_expiry: z.string().nullish(),
})
export type MTLSConfig = z.infer<typeof mtlsConfigSchema>

export const clientSchema = z.object({
  id: z.string(),
  name: z.string(),
  subject: z.string(),
  expiry: z.string().nullish(),
  revoked: z.boolean(),
  revoked_at: z.string().nullish(),
  downloaded: z.boolean(),
  created_at: z.string(),
})
export type MTLSClient = z.infer<typeof clientSchema>

export const pluginCheckSchema = z.object({ installed: z.boolean(), plugin_name: z.string(), version: z.string() })

export const whitelistDefaultsSchema = z.object({
  rules: z.string(),
  request_headers: z.string(),
  reject_message: z.string(),
  refresh_interval: z.number(),
})
export type WhitelistDefaults = z.infer<typeof whitelistDefaultsSchema>

export interface NewCA {
  common_name: string
  organization: string
  country: string
  validity_days: number
}

export interface NewClient {
  name: string
  validity_days: number
  p12_password: string
  legacy_p12: boolean
}

export const mtlsApi = {
  config: () => request('GET', '/api/mtls/config', mtlsConfigSchema),
  setEnabled: (enabled: boolean) => request('PUT', `/api/mtls/${enabled ? 'enable' : 'disable'}`, anyBody),
  createCA: (ca: NewCA) => request('POST', '/api/mtls/ca', anyBody, { body: ca }),
  deleteCA: () => request('DELETE', '/api/mtls/ca', anyBody),
  setCertsPath: (path: string) => request('PUT', '/api/mtls/config/path', anyBody, { body: { certs_base_path: path } }),
  clients: () => request('GET', '/api/mtls/clients', z.array(clientSchema).nullable()).then((r) => r ?? []),
  createClient: (client: NewClient) => request('POST', '/api/mtls/clients', clientSchema, { body: client }),
  revokeClient: (id: string) => request('PUT', `/api/mtls/clients/${encodeURIComponent(id)}/revoke`, anyBody),
  deleteClient: (id: string) => request('DELETE', `/api/mtls/clients/${encodeURIComponent(id)}`, anyBody),
  /** Takes the client's bundle. The server hands each bundle out once and then forgets its key. */
  downloadClient: (id: string, name: string) =>
    requestFile(`/api/mtls/clients/${encodeURIComponent(id)}/download`, `${name}.p12`),
  pluginCheck: () => request('GET', '/api/mtls/plugin/check', pluginCheckSchema),
  whitelistDefaults: () => request('GET', '/api/mtls/middleware/config', whitelistDefaultsSchema),
  setWhitelistDefaults: (config: WhitelistDefaults) =>
    request('PUT', '/api/mtls/middleware/config', anyBody, { body: config }),
}
