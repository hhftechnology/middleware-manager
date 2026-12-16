import type { CataloguePlugin, Plugin } from '@/api/plugins'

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

export const CATALOGUE_PAGE = 25

/** Case-insensitive match on what a person would search a catalogue by. */
export function matchesCatalogue(plugin: CataloguePlugin, query: string): boolean {
  const needle = query.trim().toLowerCase()
  if (needle === '') return true
  return [plugin.displayName, plugin.name, plugin.author, plugin.summary, plugin.import].some((field) =>
    field.toLowerCase().includes(needle),
  )
}

/** The matching plugins, most starred first, and how many matched in all. */
export function searchCatalogue(
  plugins: CataloguePlugin[],
  query: string,
): { shown: CataloguePlugin[]; total: number } {
  const matches = plugins.filter((plugin) => matchesCatalogue(plugin, query)).toSorted((a, b) => b.stars - a.stars)
  return { shown: matches.slice(0, CATALOGUE_PAGE), total: matches.length }
}
