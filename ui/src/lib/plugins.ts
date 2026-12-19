import type { CataloguePlugin, Plugin, StaticConfig } from '@/api/plugins'

export type BadgeTone = 'green' | 'neutral' | 'amber' | 'red'

/** What Traefik says about an installed plugin, in words and a badge colour. */
export function pluginState(plugin: Plugin): { label: string; tone: BadgeTone } {
  switch (plugin.status) {
    case 'enabled':
      return { label: 'Loaded', tone: 'green' }
    case 'not_loaded':
      return { label: 'Waiting for a Traefik restart', tone: 'amber' }
    case 'error':
      return { label: 'Traefik reports an error', tone: 'red' }
    case 'disabled':
      return { label: 'Turned off in Traefik', tone: 'neutral' }
    case 'configured':
      return { label: 'In the static configuration', tone: 'neutral' }
    case 'installed':
      return { label: 'Set up by Traefik at its last start', tone: 'green' }
    case 'referenced':
      return { label: "Used in Pangolin's configuration", tone: 'neutral' }
    default:
      return { label: 'Not reported by Traefik', tone: 'neutral' }
  }
}

export interface RestartNotice {
  title: string
  body: string
}

/**
 * What to say about restarting Traefik. A Traefik source reports which plugins
 * it loaded, so only the waiting ones need a restart. A Pangolin source cannot
 * report that, so every installed plugin is only known to be configured, and
 * the reminder holds for any change.
 */
export function restartNotice(installed: Plugin[]): RestartNotice | null {
  if (installed.some((plugin) => plugin.status === 'not_loaded')) {
    return {
      title: 'Restart Traefik to load new plugins',
      body: 'Traefik reads plugins only when it starts. Middlewares that use a waiting plugin work after the restart.',
    }
  }
  if (installed.some((plugin) => plugin.status === 'configured')) {
    return {
      title: 'Restart Traefik after a plugin change',
      body: 'Traefik reads plugins only when it starts, and Pangolin does not report which ones Traefik loaded. Restart Traefik after you install or remove a plugin.',
    }
  }
  return null
}

/** The installed plugins, by name. */
export function installedPlugins(plugins: Plugin[]): Plugin[] {
  return plugins.filter((plugin) => plugin.isInstalled).toSorted((a, b) => a.name.localeCompare(b.name))
}

/** How many catalogue cards a page shows at first, and the sizes to pick from. */
export const CATALOGUE_PAGE = 24
export const CATALOGUE_PAGE_SIZES = [12, 24, 48, 96] as const

/** Case-insensitive match on what a person would search a catalogue by. */
export function matchesCatalogue(plugin: CataloguePlugin, query: string): boolean {
  const needle = query.trim().toLowerCase()
  if (needle === '') return true
  return [plugin.displayName, plugin.name, plugin.author, plugin.summary, plugin.import].some((field) =>
    field.toLowerCase().includes(needle),
  )
}

/** Every matching plugin, most starred first, then by name so the order never shifts between pages. */
export function searchCatalogue(plugins: CataloguePlugin[], query: string): CataloguePlugin[] {
  return plugins
    .filter((plugin) => matchesCatalogue(plugin, query))
    .toSorted((a, b) => b.stars - a.stars || a.displayName.localeCompare(b.displayName))
}

/** The items on a 1-based page, with a page past the end read as the last one. */
export function pageOf<T>(items: T[], page: number, size: number): T[] {
  const last = Math.max(1, Math.ceil(items.length / size))
  const current = Math.min(Math.max(1, Math.floor(page)), last)
  return items.slice((current - 1) * size, current * size)
}

function words(text: string): string[] {
  return text.split(/[^\p{L}\p{N}]+/u).filter(Boolean)
}

/** Up to two letters for a plugin with no logo: "Header transformation" is HT, "geoblock" is G. */
export function pluginInitials(name: string): string {
  let parts = words(name)
  // One word in camel case, such as rewriteBody, reads as two.
  if (parts.length === 1) parts = words(name.replace(/(\p{Ll})(\p{Lu})/gu, '$1 $2'))
  const initials = parts
    .slice(0, 2)
    .map((word) => word[0] ?? '')
    .join('')
    .toUpperCase()
  return initials || '?'
}

/** The module a plugin is fetched by, without a version some sources append, for matching. */
function moduleKey(moduleName: string): string {
  return (moduleName.split('@')[0] ?? '').toLowerCase()
}

/** The catalogue entry for an installed plugin, matched on its module. */
export function catalogueEntryFor(plugin: Plugin, catalogue: CataloguePlugin[]): CataloguePlugin | undefined {
  const wanted = moduleKey(plugin.moduleName)
  return catalogue.find((entry) => moduleKey(entry.import) === wanted)
}

export interface StaticNotice {
  type: 'info' | 'warning'
  title: string
  body: string
}

/**
 * What to say about where plugins are read from. Nothing when the configured
 * file is in use; otherwise why a plugin added by hand may not show, and what
 * to change, so an empty list is never mistaken for "Traefik has no plugins".
 */
export function staticConfigNotice(config: StaticConfig | undefined): StaticNotice | null {
  switch (config?.status) {
    case 'discovered':
      return {
        type: 'info',
        title: `Reading ${config.effectivePath ?? 'another file'}`,
        body: `${config.path} is not there, so plugins are read from and added to ${config.effectivePath ?? 'the file beside it'}. Set that path in Settings to make it the one used.`,
      }
    case 'missing':
      return {
        type: 'warning',
        title: "Traefik's static configuration is not in reach",
        body: `There is no file at ${config.path}, so plugins added to Traefik by hand cannot be listed. Mount the file Traefik reads into Middleware Manager and point TRAEFIK_STATIC_CONFIG_PATH, or the path in Settings, at it.`,
      }
    case 'unreadable':
      return {
        type: 'warning',
        title: "Traefik's static configuration cannot be read",
        body: `${config.effectivePath ?? config.path} is there but could not be read as YAML, so its plugins cannot be listed. The server log says why.`,
      }
    case 'unset':
      return {
        type: 'warning',
        title: 'No static configuration path is set',
        body: "Set the path to Traefik's static configuration in Settings to list and install plugins.",
      }
    default:
      return null
  }
}
