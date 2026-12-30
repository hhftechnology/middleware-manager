import { useQuery } from '@tanstack/react-query'

import { keys } from '@/api/keys'
import { pluginsApi, type CataloguePlugin, type Plugin } from '@/api/plugins'
import { ConfirmAction } from '@/components/ConfirmAction'
import { QueryState } from '@/components/QueryState'
import { Badge } from '@/design-system/components/Badge'
import { Banner } from '@/design-system/components/Banner'
import { Button } from '@/design-system/components/Button'
import { Card } from '@/design-system/components/Card'
import { Heading, Text } from '@/design-system/components/Text'
import { catalogueEntryFor, installedPlugins, pluginState, restartNotice, staticConfigNotice } from '@/lib/plugins'

import { useChange } from '../shared/useChange'
import { CATALOGUE_FRESH_MS } from './catalogueQuery'
import { PluginLogo } from './PluginLogo'

const invalidate = [keys.plugins.all]

function RemovePlugin({ plugin }: { plugin: Plugin }) {
  const remove = useChange(() => pluginsApi.remove(plugin.moduleName), {
    invalidate,
    success: (_args, result) => result.message,
  })
  if (plugin.local) {
    // Traefik loads it from its own disk, so only its static file can take it out.
    return (
      <Text size="sm" color="subtle">
        Local plugin
      </Text>
    )
  }
  if (plugin.usageCount > 0) {
    return (
      <Text size="sm" color="subtle">
        In use
      </Text>
    )
  }
  return (
    <ConfirmAction
      trigger={
        <Button appearance="ghost" size="small" aria-label={`Remove ${plugin.name}`}>
          Remove
        </Button>
      }
      title={`Remove ${plugin.name}?`}
      description="It comes out of Traefik's static configuration. Traefik unloads it on its next restart."
      actionLabel="Remove plugin"
      onConfirm={() => remove.mutateAsync(undefined)}
    />
  )
}

/** How many middlewares use the plugin, in words. */
function usage(count: number): string {
  if (count === 0) return 'No middleware uses it'
  return count === 1 ? 'Used by 1 middleware' : `Used by ${count} middlewares`
}

function InstalledCard({ plugin, entry }: { plugin: Plugin; entry: CataloguePlugin | undefined }) {
  const state = pluginState(plugin)
  const version = plugin.installedVersion || plugin.version || (plugin.local ? 'Local' : 'Not set')
  return (
    <li aria-label={plugin.name} className="flex">
      <Card floating className="justify-between gap-3">
        <div className="flex min-w-0 items-start gap-3">
          <PluginLogo />
          <div className="flex min-w-0 flex-1 flex-col">
            <div className="flex min-w-0 flex-wrap items-baseline gap-x-2">
              <Heading level={3} size="base" truncate>
                {plugin.name}
              </Heading>
              <Text size="sm" color="subtle" mono>
                {version}
              </Text>
            </div>
            <Text size="sm" color="subtle" mono className="truncate" title={plugin.moduleName}>
              {plugin.moduleName}
            </Text>
          </div>
        </div>
        {entry?.summary ? (
          <Text size="sm" color="subtle" className="line-clamp-2">
            {entry.summary}
          </Text>
        ) : null}
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-2">
            <Badge color={state.tone}>{state.label}</Badge>
            <Text size="sm" color="subtle">
              {usage(plugin.usageCount)}
            </Text>
          </div>
          <RemovePlugin plugin={plugin} />
        </div>
      </Card>
    </li>
  )
}

/**
 * The plugins Traefik has, from its static configuration, its plugins storage
 * and the data source, as cards, and whether Traefik loaded them. When the
 * static configuration is out of reach the page says so, so an empty list is
 * never read as "no plugins".
 */
export function InstalledPlugins() {
  const plugins = useQuery({ queryKey: keys.plugins.installed, queryFn: pluginsApi.list })
  const staticConfig = useQuery({ queryKey: keys.plugins.configPath, queryFn: pluginsApi.configPath })
  // Only for the logos and summaries: the cards work without it.
  const catalogue = useQuery({
    queryKey: keys.plugins.catalogue,
    queryFn: pluginsApi.catalogue,
    retry: false,
    staleTime: CATALOGUE_FRESH_MS,
  })
  const where = staticConfigNotice(staticConfig.data)
  return (
    <div className="flex flex-col gap-4 pt-4">
      {where ? (
        <Banner type={where.type} title={where.title}>
          {where.body}
        </Banner>
      ) : null}
      <QueryState query={plugins} label="installed plugins">
        {(list) => {
          const installed = installedPlugins(list)
          const notice = restartNotice(installed)
          return (
            <>
              {notice?.urgent ? (
                <Banner type="info" title={notice.title}>
                  {notice.body}
                </Banner>
              ) : null}
              {/* A reminder that holds whatever changed, so it is a line, not a notice. */}
              {notice && !notice.urgent ? (
                <Text size="sm" color="subtle">
                  <Text render={<span />} size="sm" weight="semibold">
                    {notice.title}
                  </Text>{' '}
                  {notice.body}
                </Text>
              ) : null}
              {installed.length === 0 ? (
                <Card emphasis="default" className="items-center py-8 text-center">
                  <Text color="subtle">No plugins installed. Add one from the catalogue.</Text>
                </Card>
              ) : (
                <ul aria-label="Installed plugins" className="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3">
                  {installed.map((plugin) => (
                    <InstalledCard
                      key={plugin.moduleName || plugin.name}
                      plugin={plugin}
                      entry={catalogueEntryFor(plugin, catalogue.data ?? [])}
                    />
                  ))}
                </ul>
              )}
            </>
          )
        }}
      </QueryState>
    </div>
  )
}
