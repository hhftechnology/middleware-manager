import { z } from 'zod'

import { request } from './client'

const versionSchema = z.object({ version: z.string(), commit: z.string(), built_at: z.string() })
export type AppVersion = z.infer<typeof versionSchema>

const warningSchema = z.object({
  code: z.string(),
  message: z.string(),
  resource_id: z.string().optional(),
  router: z.string().optional(),
  middleware: z.string().optional(),
})
export type ProxyWarning = z.infer<typeof warningSchema>

const statusSchema = z.object({
  status: z.string(),
  message: z.string(),
  warnings: z.array(warningSchema),
})
export type ProxyStatus = z.infer<typeof statusSchema>

export const systemApi = {
  version: () => request('GET', '/api/version', versionSchema),
  proxyStatus: () => request('GET', '/api/traefik-config/status', statusSchema),
}
