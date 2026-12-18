import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'

import { keys } from '@/api/keys'
import { pluginsApi, type CataloguePlugin } from '@/api/plugins'
import { ChangeError } from '@/components/ChangeError'
import { LoadingRows } from '@/components/QueryState'
import { Badge } from '@/design-system/components/Badge'
import { Banner } from '@/design-system/components/Banner'
import { Button } from '@/design-system/components/Button'
import { Input } from '@/design-system/components/Input'
import { Link } from '@/design-system/components/Link'
import { Table, type TableColumn } from '@/design-system/components/Table'
import { Text } from '@/design-system/components/Text'
import { searchCatalogue } from '@/lib/plugins'

import { useChange } from '../shared/useChange'

/** An hour: the catalogue changes rarely, and fetching it is slow. */
const CATALOGUE_FRESH_MS = 60 * 60 * 1000

interface InstallButtonProps {
  plugin: CataloguePlugin
  onInstall: () => void
  pending: boolean
}

function InstallButton({ plugin, onInstall, pending }: InstallButtonProps) {
  // The original mtlswhitelist is never installed from here: the button puts
  // HHF Technology's build in its place, installed or not.
  if (plugin.replacedBy) {
    return (
      <Button
        appearance="secondary"
        size="small"
        disabled={pending}
        aria-label={`Install HHF Technology's build in place of ${plugin.displayName}`}
        onClick={onInstall}
      >
        {plugin.isInstalled ? "Switch to HHF Technology's build" : "Install HHF Technology's build"}
      </Button>
    )
  }
  if (plugin.isInstalled) return <Badge color="green">Installed</Badge>
  return (
    <Button
      appearance="secondary"
      size="small"
      disabled={pending}
      aria-label={`Install ${plugin.displayName}`}
      onClick={onInstall}
    >
      Install
    </Button>
  )
}

/** What a catalogue entry installs: the plugin itself, or the build that replaces it. */
function installTarget(plugin: CataloguePlugin): [string, string] {
  if (plugin.replacedBy) return [plugin.replacedBy, plugin.replacedByVersion ?? '']
  return [plugin.import, plugin.latestVersion]
}

/**
 * The public Traefik plugin catalogue. Installing adds a plugin to Traefik's
 * static configuration; Traefik loads it on its next restart. The catalogue
 * is fetched from the internet, so an installation without access says so
 * calmly: plugins already installed keep working.
 */
export function PluginCatalogue() {
  const [query, setQuery] = useState('')
  const catalogue = useQuery({
    queryKey: keys.plugins.catalogue,
    queryFn: pluginsApi.catalogue,
    retry: false,
    staleTime: CATALOGUE_FRESH_MS,
  })
  const install = useChange((plugin: CataloguePlugin) => pluginsApi.install(...installTarget(plugin)), {
    invalidate: [keys.plugins.all],
    success: (_plugin, result) => result.message,
  })

  const columns: TableColumn<CataloguePlugin>[] = [
    {
      key: 'displayName',
      header: 'Plugin',
      renderCell: (plugin) => (
        <div className="flex min-w-0 flex-col gap-1">
          <Link href={`https://plugins.traefik.io/plugins/${plugin.id}/${plugin.name}`} external>
            {plugin.displayName}
          </Link>
          <Text size="sm" color="subtle">
            {plugin.summary}
          </Text>
          {plugin.replacedBy ? (
            <Text size="sm">
              Not supported for mutual TLS. Install {plugin.replacedBy} instead: it refuses revoked certificates, checks
              each certificate against the chain Traefik verified, and trusts X-Forwarded-For only from proxies you
              list.
            </Text>
          ) : null}
          {plugin.recommended ? (
            <span>
              <Badge color="green">Recommended for mutual TLS</Badge>
            </span>
          ) : null}
        </div>
      ),
    },
    { key: 'author', header: 'Author' },
    { key: 'latestVersion', header: 'Version' },
    { key: 'stars', header: 'Stars', numeric: true },
    {
      key: 'actions',
      header: <span className="sr-only">Actions</span>,
      align: 'right',
      renderCell: (plugin) => (
        <InstallButton plugin={plugin} pending={install.isPending} onInstall={() => install.mutate(plugin)} />
      ),
    },
  ]

  if (catalogue.isPending) {
    return (
      <div className="pt-4">
        <LoadingRows label="the plugin catalogue" rows={6} />
      </div>
    )
  }
  if (catalogue.isError) {
    return (
      <div className="pt-4">
        <Banner
          type="info"
          title="The plugin catalogue is out of reach"
          action={
            <Button appearance="secondary" size="small" onClick={() => void catalogue.refetch()}>
              Try again
            </Button>
          }
        >
          Middleware Manager could not reach plugins.traefik.io. Installed plugins keep working, and you can try again
          once this server is online.
        </Banner>
      </div>
    )
  }

  const { shown, total } = searchCatalogue(catalogue.data, query)
  return (
    <div className="flex flex-col gap-4 pt-4">
      <ChangeError error={install.error} />
      <Input
        aria-label="Search the catalogue"
        placeholder="Search by name, author or purpose"
        value={query}
        onValueChange={(next) => setQuery(next)}
      />
      <Table<CataloguePlugin>
        label="Plugin catalogue"
        idKey="id"
        columns={columns}
        data={shown}
        emptyState="No plugin matches that search."
      />
      {total > shown.length ? (
        <Text size="sm" color="subtle">
          Showing the {shown.length} most starred of {total}. Search to narrow it down.
        </Text>
      ) : null}
    </div>
  )
}
