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
  /** Whether the server can serve this plugin's logo from pluginIconPath. */
  hasIcon: z.boolean().nullish(),
})
export type CataloguePlugin = z.infer<typeof cataloguePluginSchema>

const changeSchema = z.object({ message: z.string(), moduleName: z.string() })

/**
 * Where the static configuration is read from. `path` is the one set in
 * Settings; `effectivePath` the file in use, another usual name in the same
 * folder when the set one is not there. `status` says whether it was found.
 */
export const staticConfigSchema = z.object({
  path: z.string(),
  effectivePath: z.string().optional(),
  status: z.enum(['found', 'discovered', 'missing', 'unreadable', 'unset']).optional(),
})
export type StaticConfig = z.infer<typeof staticConfigSchema>

export const pluginUpdateSchema = z.object({
  name: z.string(),
  moduleName: z.string(),
  displayName: z.string(),
  catalogueId: z.string(),
  /** Whether the server can serve this plugin's logo. */
  hasIcon: z.boolean().optional(),
  /** The entry in the static configuration the update changes. */
  pluginKey: z.string().optional(),
  installedVersion: z.string(),
  latestVersion: z.string(),
})
export type PluginUpdate = z.infer<typeof pluginUpdateSchema>

/**
 * `checked` is false when the catalogue could not be read to compare against,
 * `complete` false when the static configuration could not be read, so plugins
 * added there may be missing, and `stale` true when the catalogue compared
 * against is the last one fetched, because a newer fetch failed.
 */
export const pluginUpdatesSchema = z.object({
  checked: z.boolean(),
  complete: z.boolean().optional(),
  stale: z.boolean().optional(),
  updates: z.array(pluginUpdateSchema).nullable().transform((updates) => updates ?? []),
})
export type PluginUpdates = z.infer<typeof pluginUpdatesSchema>

/** Where the server serves a catalogue plugin's logo, from this origin. */
export function pluginIconPath(catalogueId: string): string {
  return `/api/plugins/catalogue/${encodeURIComponent(catalogueId)}/icon`
}

export const pluginsApi = {
  list: () => request('GET', '/api/plugins', z.array(pluginSchema).nullable()).then((r) => r ?? []),
  catalogue: () =>
    request('GET', '/api/plugins/catalogue', z.array(cataloguePluginSchema).nullable()).then((r) => r ?? []),
  install: (moduleName: string, version: string) =>
    request('POST', '/api/plugins/install', changeSchema, { body: { moduleName, version } }),
  /**
   * Updates one entry of the static configuration. The server refuses it
   * when the entry is gone, loads another module, or is no longer at
   * `fromVersion`, so an old offer cannot undo a newer change.
   */
  update: (moduleName: string, version: string, pluginKey: string, fromVersion: string) =>
    request('POST', '/api/plugins/install', changeSchema, { body: { moduleName, version, pluginKey, fromVersion } }),
  remove: (moduleName: string) => request('DELETE', '/api/plugins/remove', changeSchema, { body: { moduleName } }),
  updates: () => request('GET', '/api/plugins/updates', pluginUpdatesSchema),
  configPath: () => request('GET', '/api/plugins/configpath', staticConfigSchema),
  setConfigPath: (path: string) => request('PUT', '/api/plugins/configpath', z.unknown(), { body: { path } }),
}
