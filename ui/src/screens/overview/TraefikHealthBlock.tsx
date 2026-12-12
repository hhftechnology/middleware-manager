import type { UseQueryResult } from '@tanstack/react-query'
import { Activity } from 'lucide-react'

import type { TraefikOverview } from '@/api/traefik'
import { QueryState } from '@/components/QueryState'
import { AppLink } from '@/components/RouterLinks'
import { ContentBlock } from '@/design-system/components/ContentBlock'
import { Table, type TableColumn } from '@/design-system/components/Table'

type Counts = TraefikOverview['http']['routers']

interface Row {
  protocol: string
  routers: Counts
  services: Counts
  middlewares: Counts
}

/** "6", or "6, 1 error, 2 warnings" when Traefik has complaints. */
export function describeCounts(counts: Counts): string {
  const parts = [String(counts.total)]
  if (counts.errors > 0) parts.push(`${counts.errors} ${counts.errors === 1 ? 'error' : 'errors'}`)
  if (counts.warnings > 0) parts.push(`${counts.warnings} ${counts.warnings === 1 ? 'warning' : 'warnings'}`)
  return parts.join(', ')
}

const countColumn = (key: 'routers' | 'services' | 'middlewares', header: string): TableColumn<Row> => ({
  key,
  header,
  renderCell: (row) => describeCounts(row[key]),
})

const COLUMNS: TableColumn<Row>[] = [
  { key: 'protocol', header: 'Protocol' },
  countColumn('routers', 'Routers'),
  countColumn('services', 'Services'),
  countColumn('middlewares', 'Middlewares'),
]

/** What Traefik itself reports, as counts per protocol. */
export function TraefikHealthBlock({ overview }: { overview: UseQueryResult<TraefikOverview> }) {
  return (
    <ContentBlock headingLevel={2}>
      <ContentBlock.Header icon={Activity} actions={<AppLink to="/traefik/routers">Open live view</AppLink>}>
        Traefik
      </ContentBlock.Header>
      <ContentBlock.Content>
        <QueryState query={overview} label="Traefik's overview" rows={3}>
          {(data) => (
            <Table<Row>
              label="Traefik counts by protocol"
              idKey="protocol"
              columns={COLUMNS}
              data={[
                { protocol: 'HTTP', ...data.http },
                { protocol: 'TCP', ...data.tcp },
                { protocol: 'UDP', ...data.udp },
              ]}
            />
          )}
        </QueryState>
      </ContentBlock.Content>
    </ContentBlock>
  )
}
