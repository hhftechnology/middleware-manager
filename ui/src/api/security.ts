import { z } from 'zod'

import { anyBody, request } from './client'

export const secureHeadersSchema = z.object({
  x_content_type_options: z.string(),
  x_frame_options: z.string(),
  x_xss_protection: z.string(),
  hsts: z.string(),
  referrer_policy: z.string(),
  csp: z.string(),
  permissions_policy: z.string(),
})
export type SecureHeaders = z.infer<typeof secureHeadersSchema>

export const securityConfigSchema = z.object({
  tls_hardening_enabled: z.boolean(),
  secure_headers_enabled: z.boolean(),
  post_quantum_only: z.boolean(),
  secure_headers: secureHeadersSchema,
})
export type SecurityConfig = z.infer<typeof securityConfigSchema>

const duplicatesSchema = z.object({
  has_duplicates: z.boolean(),
  duplicates: z.array(z.object({ name: z.string(), provider: z.string() }).passthrough()).nullish(),
  api_available: z.boolean(),
  warning_message: z.string().optional(),
})
export type DuplicateCheck = z.infer<typeof duplicatesSchema>

type Switch = 'tls-hardening' | 'post-quantum-only' | 'secure-headers'

export const securityApi = {
  config: () => request('GET', '/api/security/config', securityConfigSchema),
  toggle: (feature: Switch, enabled: boolean) =>
    request('PUT', `/api/security/${feature}/${enabled ? 'enable' : 'disable'}`, anyBody),
  setSecureHeaders: (headers: SecureHeaders) =>
    request('PUT', '/api/security/secure-headers/config', anyBody, { body: headers }),
  checkDuplicates: (name: string, pluginName: string) =>
    request('POST', '/api/security/check-duplicates', duplicatesSchema, { body: { name, plugin_name: pluginName } }),
}
