import type { Resource } from '@/api/resources'
import { resourcePath } from '@/app/routes'
import { AppLink } from '@/components/RouterLinks'
import { Badge } from '@/design-system/components/Badge'
import { Table, type TableColumn } from '@/design-system/components/Table'
import { Text } from '@/design-system/components/Text'
import { middlewareCount, protections } from '@/lib/resources'
import {
  gatewayCoverageDiffers,
  gatewayDescription,
  gatewayMiddlewares,
  gatewayRoleLabel,
  type LogicalResource,
} from '@/lib/resourceGroups'

/** How many distinct middlewares run on a logical resource's routers. */
function logicalMiddlewareCount(resource: LogicalResource): number {
  return resource.kind === 'gateway' ? gatewayMiddlewares(resource.routers).length : middlewareCount(resource.primary)
}

/**
 * The protections turned on for any of its routers, in words. One that is on
 * only some of a gateway's routers says how many, so it does not read as on
 * them all.
 */
function logicalProtections(resource: LogicalResource): string {
  const total = resource.routers.length
  const counts = new Map<string, number>()
  for (const router of resource.routers) {
    for (const protection of protections(router)) counts.set(protection, (counts.get(protection) ?? 0) + 1)
  }
  const words = [...counts].map(([protection, on]) =>
    on === total ? protection : `${protection} (${on} of ${total} router${total === 1 ? '' : 's'})`,
  )
  return words.join(', ') || 'None'
}

const COLUMNS: TableColumn<LogicalResource>[] = [
  {
    key: 'host',
    header: 'Host',
    rowTarget: true,
    renderCell: (resource) => (
      <div className="flex flex-col gap-0.5">
        <AppLink to={resourcePath(resource.primary.id)}>{resource.host || resource.primary.pangolin_router_id}</AppLink>
        {resource.kind === 'gateway' ? (
          <Text size="sm" color="subtle">
            {gatewayDescription(resource)}, {resource.routers.length} routers
          </Text>
        ) : null}
      </div>
    ),
  },
  {
    key: 'status',
    header: 'Status',
    renderCell: (resource) => (
      <Badge color={resource.status === 'active' ? 'green' : 'neutral'}>
        {resource.status === 'active' ? 'Active' : 'Disabled'}
      </Badge>
    ),
  },
  {
    key: 'middlewares',
    header: 'Middlewares',
    numeric: true,
    sortValue: logicalMiddlewareCount,
    renderCell: (resource) =>
      resource.kind === 'gateway' && gatewayCoverageDiffers(resource.routers) ? (
        <span className="inline-flex items-center gap-2">
          {logicalMiddlewareCount(resource)}
          <Badge color="yellow">Not on every router</Badge>
        </span>
      ) : (
        logicalMiddlewareCount(resource)
      ),
  },
  {
    key: 'protections',
    header: 'Protection',
    sortable: false,
    renderCell: logicalProtections,
  },
  { key: 'source_type', header: 'Source' },
]

/** The routers of one browser gateway, each opening its own settings. */
function GatewayRouters({ resource }: { resource: LogicalResource }) {
  const columns: TableColumn<Resource>[] = [
    {
      key: 'group_role',
      header: 'Router',
      renderCell: (router) => (
        <AppLink to={resourcePath(router.id)}>{gatewayRoleLabel(router.group_role) || router.pangolin_router_id}</AppLink>
      ),
    },
    {
      key: 'pangolin_router_id',
      header: 'Router name',
      renderCell: (router) => (
        <Text size="sm" mono>
          {router.pangolin_router_id}
        </Text>
      ),
    },
    { key: 'middlewares', header: 'Middlewares', numeric: true, renderCell: middlewareCount },
  ]
  return (
    <Table<Resource>
      label={`Routers of ${resource.host}`}
      idKey="id"
      density="compact"
      columns={columns}
      data={resource.routers}
    />
  )
}

export function ResourcesTable({ resources, filtered }: { resources: LogicalResource[]; filtered: boolean }) {
  return (
    <Table<LogicalResource>
      label="Resources"
      sortable
      idKey="key"
      columns={COLUMNS}
      data={resources}
      rowLabel={(resource) => resource.host || resource.primary.pangolin_router_id}
      renderExpanded={(resource) => (resource.kind === 'gateway' ? <GatewayRouters resource={resource} /> : null)}
      emptyState={filtered ? 'No resource matches that filter.' : 'Pangolin has no resources here yet.'}
    />
  )
}
