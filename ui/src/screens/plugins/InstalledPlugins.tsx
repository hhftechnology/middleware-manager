import { useQuery } from '@tanstack/react-query'

import { keys } from '@/api/keys'
import { pluginsApi, type Plugin } from '@/api/plugins'
import { ConfirmAction } from '@/components/ConfirmAction'
import { QueryState } from '@/components/QueryState'
import { Badge } from '@/design-system/components/Badge'
import { Banner } from '@/design-system/components/Banner'
import { Button } from '@/design-system/components/Button'
import { Table, type TableColumn } from '@/design-system/components/Table'
import { Text } from '@/design-system/components/Text'
import { installedPlugins, pluginState, restartNotice } from '@/lib/plugins'

import { useChange } from '../shared/useChange'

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

const COLUMNS: TableColumn<Plugin>[] = [
  {
    key: 'name',
    header: 'Plugin',
   
    renderCell: (plugin) => (
      <div className="flex min-w-0 flex-col">
        <Text weight="semibold">{plugin.name}</Text>
        <Text size="sm" color="subtle" mono>
          {plugin.moduleName}
        </Text>
      </div>
    ),
  },
  {
    key: 'version',
    header: 'Version',
    sortable: false,
    renderCell: (plugin) => plugin.installedVersion || plugin.version || (plugin.local ? 'Local' : 'Not set'),
  },
  {
    key: 'status',
    header: 'Traefik',
    sortValue: (plugin) => pluginState(plugin).label,
    renderCell: (plugin) => {
      const state = pluginState(plugin)
      return <Badge color={state.tone}>{state.label}</Badge>
    },
  },
  { key: 'usageCount', header: 'Used by', numeric: true },
  {
    key: 'actions',
    sortable: false,
    header: <span className="sr-only">Actions</span>,
    align: 'right',
    renderCell: (plugin) => <RemovePlugin plugin={plugin} />,
  },
]

/** The plugins in Traefik's static configuration and whether Traefik has loaded them. */
export function InstalledPlugins() {
  const plugins = useQuery({ queryKey: keys.plugins.installed, queryFn: pluginsApi.list })
  return (
    <div className="flex flex-col gap-4 pt-4">
      <QueryState query={plugins} label="installed plugins">
        {(list) => {
          const installed = installedPlugins(list)
          const notice = restartNotice(installed)
          return (
            <>
              {notice ? (
                <Banner type="info" title={notice.title}>
                  {notice.body}
                </Banner>
              ) : null}
              <Table<Plugin>
                label="Installed plugins"
                sortable
                idKey="moduleName"
                columns={COLUMNS}
                data={installed}
                emptyState="No plugins installed. Add one from the catalogue."
              />
            </>
          )
        }}
      </QueryState>
    </div>
  )
}
