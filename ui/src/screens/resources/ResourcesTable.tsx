import type { Resource } from '@/api/resources'
import { resourcePath } from '@/app/routes'
import { Badge } from '@/design-system/components/Badge'
import { AppLink } from '@/components/RouterLinks'
import { Table, type TableColumn } from '@/design-system/components/Table'
import { middlewareCount, protections, resourceName } from '@/lib/resources'

const COLUMNS: TableColumn<Resource>[] = [
  {
    key: 'host',
    header: 'Host',
    rowTarget: true,
    sortable: true,
    renderCell: (resource) => (
      <AppLink to={resourcePath(resource.id)}>
        {resourceName(resource)}
      </AppLink>
    ),
  },
  {
    key: 'status',
    header: 'Status',
    sortable: true,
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
    sortValue: middlewareCount,
    sortable: true,
    renderCell: (resource) => middlewareCount(resource),
  },
  {
    key: 'protections',
    header: 'Protection',
    renderCell: (resource) => protections(resource).join(', ') || 'None',
  },
  { key: 'source_type', header: 'Source' },
]

export function ResourcesTable({ resources, filtered }: { resources: Resource[]; filtered: boolean }) {
  return (
    <Table<Resource>
      label="Resources"
      idKey="id"
      columns={COLUMNS}
      data={resources}
      emptyState={filtered ? 'No resource matches that filter.' : 'Pangolin has no resources here yet.'}
    />
  )
}
