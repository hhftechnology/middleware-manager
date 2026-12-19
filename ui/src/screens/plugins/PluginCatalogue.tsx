import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Star } from 'lucide-react'

import { keys } from '@/api/keys'
import { pluginsApi, type CataloguePlugin } from '@/api/plugins'
import { ChangeError } from '@/components/ChangeError'
import { LoadingRows } from '@/components/QueryState'
import { Badge } from '@/design-system/components/Badge'
import { Banner } from '@/design-system/components/Banner'
import { Button } from '@/design-system/components/Button'
import { Card } from '@/design-system/components/Card'
import { Icon } from '@/design-system/components/Icon'
import { Input } from '@/design-system/components/Input'
import { Link } from '@/design-system/components/Link'
import { Pagination } from '@/design-system/components/Pagination'
import { Heading, Text } from '@/design-system/components/Text'
import { CATALOGUE_PAGE, CATALOGUE_PAGE_SIZES, pageOf, searchCatalogue } from '@/lib/plugins'

import { useChange } from '../shared/useChange'
import { CATALOGUE_FRESH_MS } from './catalogueQuery'
import { PluginLogo } from './PluginLogo'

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

interface CatalogueCardProps {
  plugin: CataloguePlugin
  onInstall: () => void
  pending: boolean
}

function CatalogueCard({ plugin, onInstall, pending }: CatalogueCardProps) {
  return (
    <li aria-label={plugin.displayName} className="flex">
      <Card floating className="justify-between gap-3">
        <div className="flex min-w-0 items-start gap-3">
          <PluginLogo name={plugin.displayName} catalogueId={plugin.id} hasIcon={plugin.hasIcon} />
          <div className="flex min-w-0 flex-1 flex-col">
            <Heading level={3} size="base">
              <Link href={`https://plugins.traefik.io/plugins/${plugin.id}/${plugin.name}`} external>
                {plugin.displayName}
              </Link>
            </Heading>
            <Text size="sm" color="subtle">
              <span className="font-mono">{plugin.latestVersion}</span> by {plugin.author}
            </Text>
          </div>
          <Text size="sm" color="subtle" className="flex shrink-0 items-center gap-1" aria-label={`${plugin.stars} stars`}>
            <Icon icon={Star} size="small" />
            {plugin.stars}
          </Text>
        </div>
        <Text size="sm" color="subtle" className="line-clamp-3">
          {plugin.summary}
        </Text>
        {plugin.replacedBy ? (
          <Text size="sm">
            Not supported for mutual TLS. Install {plugin.replacedBy} instead: it refuses revoked certificates, checks
            each certificate against the chain Traefik verified, and trusts X-Forwarded-For only from proxies you list.
          </Text>
        ) : null}
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-2">
            <Badge color="blue">{plugin.type}</Badge>
            {plugin.recommended ? <Badge color="green">Recommended for mutual TLS</Badge> : null}
          </div>
          <InstallButton plugin={plugin} pending={pending} onInstall={onInstall} />
        </div>
      </Card>
    </li>
  )
}

/**
 * The public Traefik plugin catalogue, as cards a page at a time, most starred
 * first. Installing adds a plugin to Traefik's static configuration; Traefik
 * loads it on its next restart. The catalogue is fetched from the internet, so
 * an installation without access says so calmly: plugins already installed
 * keep working.
 */
export function PluginCatalogue() {
  const [query, setQuery] = useState('')
  const [page, setPage] = useState(1)
  const [pageSize, setPageSize] = useState<number>(CATALOGUE_PAGE)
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

  const matches = searchCatalogue(catalogue.data, query)
  const shown = pageOf(matches, page, pageSize)
  return (
    <div className="flex flex-col gap-4 pt-4">
      <ChangeError error={install.error} />
      <Input
        aria-label="Search the catalogue"
        placeholder="Search by name, author or purpose"
        value={query}
        onValueChange={(next) => {
          setQuery(next)
          setPage(1)
        }}
      />
      {shown.length === 0 ? (
        <Card className="items-center py-8 text-center">
          <Text color="subtle">No plugin matches that search.</Text>
        </Card>
      ) : (
        <ul aria-label="Plugin catalogue" className="grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3">
          {shown.map((plugin) => (
            <CatalogueCard
              key={plugin.id}
              plugin={plugin}
              pending={install.isPending}
              onInstall={() => install.mutate(plugin)}
            />
          ))}
        </ul>
      )}
      {matches.length > 0 ? (
        <Pagination
          aria-label="Catalogue pages"
          totalItems={matches.length}
          page={page}
          onPageChange={setPage}
          pageSize={pageSize}
          onPageSizeChange={(next) => {
            setPageSize(next)
            setPage(1)
          }}
          pageSizeOptions={CATALOGUE_PAGE_SIZES}
        />
      ) : null}
    </div>
  )
}
