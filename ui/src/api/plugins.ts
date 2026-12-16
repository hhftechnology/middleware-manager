import { z } from 'zod'

import { request } from './client'

export const pluginSchema = z.object({
  name: z.string(),
  moduleName: z.string(),
  version: z.string(),
  type: z.string(),
  description: z.string().optional(),
  status: z.string(),
  error: z.string().optional(),
  isInstalled: z.boolean(),
  installedVersion: z.string().optional(),
  local: z.boolean().optional(),
  usageCount: z.number(),
  usedBy: z.array(z.string()).nullish(),
})
export type Plugin = z.infer<typeof pluginSchema>

export const cataloguePluginSchema = z.object({
  id: z.string(),
  name: z.string(),
  displayName: z.string(),
  author: z.string(),
  type: z.string(),
  import: z.string(),
  summary: z.string(),
  latestVersion: z.string(),
  versions: z.array(z.string()).nullish(),
  stars: z.number(),
  isInstalled: z.boolean(),
  /** Set on the original mtlswhitelist: the build to install in its place. */
  replacedBy: z.string().nullish(),
  replacedByVersion: z.string().nullish(),
  /** Set on HHF Technology's mtlswhitelist, the build mutual TLS supports. */
  recommended: z.boolean().nullish(),
})
export type CataloguePlugin = z.infer<typeof cataloguePluginSchema>

const changeSchema = z.object({ message: z.string(), moduleName: z.string() })
const pathSchema = z.object({ path: z.string() })

export const pluginsApi = {
  list: () => request('GET', '/api/plugins', z.array(pluginSchema).nullable()).then((r) => r ?? []),
  catalogue: () =>
    request('GET', '/api/plugins/catalogue', z.array(cataloguePluginSchema).nullable()).then((r) => r ?? []),
  install: (moduleName: string, version: string) =>
    request('POST', '/api/plugins/install', changeSchema, { body: { moduleName, version } }),
  remove: (moduleName: string) => request('DELETE', '/api/plugins/remove', changeSchema, { body: { moduleName } }),
  configPath: () => request('GET', '/api/plugins/configpath', pathSchema).then((r) => r.path),
  setConfigPath: (path: string) => request('PUT', '/api/plugins/configpath', z.unknown(), { body: { path } }),
}
