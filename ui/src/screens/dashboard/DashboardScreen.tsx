import { useQuery } from '@tanstack/react-query'

import { datasourceApi } from '@/api/datasource'
import { keys } from '@/api/keys'
import { middlewaresApi } from '@/api/middlewares'
import { pluginsApi } from '@/api/plugins'
import { resourcesApi } from '@/api/resources'
import { servicesApi } from '@/api/services'
import { traefikApi } from '@/api/traefik'
import { Screen } from '@/components/Screen'
import { MetricCard, MetricGrid } from '@/design-system/components/Metric'
import { logicalResources } from '@/lib/resourceGroups'

import { EntrypointProblems } from '../shared/Entrypoints'
import { ProxyWarnings } from '../shared/ProxyWarnings'
import { ConnectionBlock } from './ConnectionBlock'
import { ProjectBlock } from './ProjectBlock'
import { EntrypointsBlock, TraefikOverviewBlocks } from './TraefikBlocks'

function count(value: number | undefined): string {
  return value === undefined ? '—' : String(value)
}

/**
 * The first screen: what Middleware Manager looks after, then Traefik as its
 * own dashboard shows it, with every figure read from the manager's API.
 */
export function DashboardScreen() {
  const resources = useQuery({ queryKey: keys.resources.list('active'), queryFn: () => resourcesApi.list('active') })
  const middlewares = useQuery({ queryKey: keys.middlewares.all, queryFn: middlewaresApi.list })
  const services = useQuery({ queryKey: keys.services.all, queryFn: servicesApi.list })
  const plugins = useQuery({ queryKey: keys.plugins.installed, queryFn: pluginsApi.list })
  const overview = useQuery({ queryKey: keys.traefik.part('overview'), queryFn: traefikApi.overview })
  const sources = useQuery({ queryKey: keys.datasource.all, queryFn: datasourceApi.list })
  const entrypoints = useQuery({ queryKey: keys.traefik.part('entrypoints'), queryFn: traefikApi.entrypoints })

  const installed = plugins.data?.filter((plugin) => plugin.isInstalled).length

  return (
    <Screen title="Dashboard">
      <EntrypointProblems />
      <ProxyWarnings />
      <MetricGrid columns={4}>
        <MetricCard label="Active resources" value={count(resources.data ? logicalResources(resources.data).length : undefined)} />
        <MetricCard label="Middlewares" value={count(middlewares.data?.length)} />
        <MetricCard label="Services" value={count(services.data?.length)} />
        <MetricCard label="Plugins installed" value={count(installed)} />
      </MetricGrid>
      {/* A ContentBlock is h-full so tiles in a grid row end level. Straight in the
          page's column, which has a fixed height, that makes each block as tall
          as the window. In their own column they are as tall as what they hold. */}
      <div className="flex flex-col gap-4">
        <ConnectionBlock sources={sources} />
        <EntrypointsBlock entrypoints={entrypoints} />
        <TraefikOverviewBlocks overview={overview} />
        <ProjectBlock />
      </div>
    </Screen>
  )
}
