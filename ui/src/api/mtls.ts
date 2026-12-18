import { z } from 'zod'

import { anyBody, request, requestFile } from './client'

export const mtlsConfigSchema = z.object({
  enabled: z.boolean(),
  ca_subject: z.string(),
  certs_base_path: z.string(),
  has_ca: z.boolean(),
  client_count: z.number(),
  ca_expiry: z.string().nullish(),
  /** "intermediate" when a root signs an issuing intermediate, "single" for a CA made before that. */
  layout: z.string().nullish(),
  issuer_expiry: z.string().nullish(),
  /** "encrypted", "unencrypted", "locked" or "wrong_passphrase". */
  key_protection: z.string().nullish(),
  previous_ca_subject: z.string().nullish(),
  previous_ca_until: z.string().nullish(),
  previous_ca_fingerprint: z.string().nullish(),
  revoked_count: z.number().nullish(),
  /** Folders that still hold files of a deleted authority, which Remove leftover files tries again. */
  ca_files_left: z.array(z.string()).nullish(),
})
export type MTLSConfig = z.infer<typeof mtlsConfigSchema>

/**
 * The answer to deleting the CA. warning is set when the CA was deleted but
 * some of its files could not be removed, and says which folders to clear.
 */
export const deleteCASchema = z.object({
  message: z.string().optional(),
  warning: z.string().optional(),
  folders_left: z.array(z.string()).optional(),
  manual_folders: z.array(z.string()).optional(),
  cleanup_progress_warning: z.string().optional(),
})

export type CAFileCleanupResult = z.infer<typeof deleteCASchema>

export const clientSchema = z.object({
  id: z.string(),
  name: z.string(),
  subject: z.string(),
  expiry: z.string().nullish(),
  revoked: z.boolean(),
  revoked_at: z.string().nullish(),
  downloaded: z.boolean(),
  created_at: z.string(),
  serial: z.string().nullish(),
  /** "current", "previous" during a rollover, or "retired" once its CA is no longer trusted. */
  ca_status: z.string().nullish(),
})
export type MTLSClient = z.infer<typeof clientSchema>

export const pluginCheckSchema = z.object({
  installed: z.boolean(),
  plugin_name: z.string(),
  version: z.string(),
  module: z.string().nullish(),
  status: z.enum(['missing', 'other_build', 'outdated', 'ready']).nullish(),
  revocation_module: z.string().nullish(),
  required_version: z.string().nullish(),
  supports_revocation: z.boolean().nullish(),
})

export const revokeResultSchema = z
  .object({
    enforced: z.boolean().nullish(),
    supported: z.boolean().nullish(),
    message: z.string().nullish(),
    state: z.string().nullish(),
  })
  .passthrough()
  .nullish()

/** Whether Traefik refuses the revoked certificates yet, read back from Traefik's API. */
export const revocationStatusSchema = z.object({
  state: z.enum(['none', 'recorded', 'pending', 'enforced', 'unchecked']),
  message: z.string(),
  middlewares: z.number().nullish(),
  failing: z.array(z.string()).nullish(),
  pending: z.array(z.string()).nullish(),
})
export type RevocationStatus = z.infer<typeof revocationStatusSchema>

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

export interface CARollover extends NewCA {
  overlap_days: number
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
  deleteCA: () => request('DELETE', '/api/mtls/ca', deleteCASchema),
  /** Tries again to remove a deleted authority's files. It never changes the current authority. */
  cleanupCAFiles: () => request('POST', '/api/mtls/ca/cleanup', deleteCASchema),
  rolloverCA: (ca: CARollover) => request('POST', '/api/mtls/ca/rollover', anyBody, { body: ca }),
  /** Names the replaced authority the page showed, so a stale confirmation changes nothing. */
  endCAOverlap: (previousFingerprint: string) =>
    request('POST', '/api/mtls/ca/end-overlap', anyBody, {
      body: { previous_ca_fingerprint: previousFingerprint },
    }),
  /** Takes the signed revocation list, for clients that check one themselves. */
  downloadCRL: () => requestFile('/api/mtls/crl', 'crl.pem'),
  setCertsPath: (path: string) => request('PUT', '/api/mtls/config/path', anyBody, { body: { certs_base_path: path } }),
  clients: () => request('GET', '/api/mtls/clients', z.array(clientSchema).nullable()).then((r) => r ?? []),
  createClient: (client: NewClient) => request('POST', '/api/mtls/clients', clientSchema, { body: client }),
  revokeClient: (id: string) =>
    request('PUT', `/api/mtls/clients/${encodeURIComponent(id)}/revoke`, revokeResultSchema),
  deleteClient: (id: string) => request('DELETE', `/api/mtls/clients/${encodeURIComponent(id)}`, anyBody),
  /** Takes the client's bundle. The server hands each bundle out once and then forgets its key. */
  downloadClient: (id: string, name: string) =>
    // The server hands the bundle over only to a request that carries this
    // header. A script adds it, so a link or an image on another page cannot
    // use the one download up.
    requestFile(`/api/mtls/clients/${encodeURIComponent(id)}/download`, `${name}.p12`, {
      'X-Middleware-Manager-Download': '1',
    }),
  revocation: () => request('GET', '/api/mtls/revocation', revocationStatusSchema),
  pluginCheck: () => request('GET', '/api/mtls/plugin/check', pluginCheckSchema),
  whitelistDefaults: () => request('GET', '/api/mtls/middleware/config', whitelistDefaultsSchema),
  setWhitelistDefaults: (config: WhitelistDefaults) =>
    request('PUT', '/api/mtls/middleware/config', anyBody, { body: config }),
}
