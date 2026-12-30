import type { UseQueryResult } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { Activity, Boxes, DoorOpen, Network, ToggleRight } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'

import type { TraefikEntrypoint, TraefikOverview } from '@/api/traefik'
import { FactList } from '@/components/FactList'
import { QueryState } from '@/components/QueryState'
import { AppLink } from '@/components/RouterLinks'
import { Badge } from '@/design-system/components/Badge'
import { ContentBlock } from '@/design-system/components/ContentBlock'
import { Table, type TableColumn } from '@/design-system/components/Table'
import { Text } from '@/design-system/components/Text'
import { Token } from '@/design-system/components/Token'

/** A block of the dashboard, already holding what it shows. */
function Block({
  title,
  icon,
  action,
  children,
}: {
  title: string
  icon: LucideIcon
  action?: ReactNode
  children: ReactNode
}) {
  return (
    <ContentBlock headingLevel={2} data-block={title}>
      <ContentBlock.Header icon={icon} actions={action}>
        {title}
      </ContentBlock.Header>
      <ContentBlock.Content>{children}</ContentBlock.Content>
    </ContentBlock>
  )
}

/** A block of the dashboard that loads what it shows. */
function Section<T>({
  title,
  icon,
  query,
  label,
  action,
  children,
}: {
  title: string
  icon: LucideIcon
  query: UseQueryResult<T>
  label: string
  action?: ReactNode
  children: (data: T) => ReactNode
}) {
  return (
    <Block title={title} icon={icon} action={action}>
      <QueryState query={query} label={label} rows={2}>
        {children}
      </QueryState>
    </Block>
  )
}

/** Where Traefik listens: each entry point with its address. */
export function EntrypointsBlock({ entrypoints }: { entrypoints: UseQueryResult<TraefikEntrypoint[]> }) {
  return (
    <Section
      title="Entry points"
      icon={DoorOpen}
      query={entrypoints}
      label="Traefik's entry points"
      action={<AppLink to="/traefik/entrypoints">Open live view</AppLink>}
    >
      {(data) =>
        data.length === 0 ? (
          <Text color="subtle">Traefik reports no entry points.</Text>
        ) : (
          <FactList
            columns={4}
            facts={data.map((entrypoint) => ({ term: entrypoint.name, value: entrypoint.address, mono: true }))}
          />
        )
      }
    </Section>
  )
}

type Protocol = 'http' | 'tcp' | 'udp'
type Kind = 'routers' | 'services' | 'middlewares'

const PROTOCOL_NAME: Record<Protocol, string> = { http: 'HTTP', tcp: 'TCP', udp: 'UDP' }

/** UDP has no middlewares in Traefik, so it has two rows. */
const KINDS: Record<Protocol, Kind[]> = {
  http: ['routers', 'services', 'middlewares'],
  tcp: ['routers', 'services', 'middlewares'],
  udp: ['routers', 'services'],
}

interface HealthRow {
  id: string
  name: string
  to: string
  total: number
  warnings: number
  errors: number
}

/** How a row stands, in words, with the colour that repeats them. */
function standing(row: HealthRow): { label: string; color: 'green' | 'amber' | 'red' | 'neutral' } {
  if (row.errors > 0) return { label: row.errors === 1 ? '1 with an error' : `${row.errors} with errors`, color: 'red' }
  if (row.warnings > 0) {
    return { label: row.warnings === 1 ? '1 with a warning' : `${row.warnings} with warnings`, color: 'amber' }
  }
  return row.total === 0 ? { label: 'None', color: 'neutral' } : { label: 'All fine', color: 'green' }
}

const HEALTH_COLUMNS: TableColumn<HealthRow>[] = [
  { key: 'name', header: 'In Traefik', renderCell: (row) => <AppLink to={row.to}>{row.name}</AppLink> },
  { key: 'total', header: 'Total', numeric: true },
  { key: 'warnings', header: 'Warnings', numeric: true },
  { key: 'errors', header: 'Errors', numeric: true },
  {
    key: 'standing',
    header: 'Status',
    renderCell: (row) => {
      const { label, color } = standing(row)
      return <Badge color={color}>{label}</Badge>
    },
  },
]

/**
 * How Traefik's routers, services and middlewares stand, one row for each
 * kind of each protocol, as its own dashboard counts them. Each row opens the
 * live view that lists them.
 */
function HealthBlock({ data }: { data: TraefikOverview }) {
  const rows: HealthRow[] = (Object.keys(KINDS) as Protocol[]).flatMap((protocol) =>
    KINDS[protocol].map((kind) => ({
      id: `${protocol}-${kind}`,
      name: `${PROTOCOL_NAME[protocol]} ${kind}`,
      to: `/traefik/${kind}`,
      ...data[protocol][kind],
    })),
  )
  return (
    <Block title="Traefik health" icon={Activity}>
      <Table<HealthRow> label="Traefik health" idKey="id" columns={HEALTH_COLUMNS} data={rows} />
    </Block>
  )
}

/** "Prometheus", or "Off" when Traefik names nothing. */
function feature(value: string | undefined): string {
  return value ? value.charAt(0).toUpperCase() + value.slice(1) : 'Off'
}

/** Which of Traefik's optional features are on, and where it reads its configuration from. */
function SetupBlocks({ data }: { data: TraefikOverview }) {
  return (
    <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
      <Block title="Features" icon={ToggleRight}>
        <FactList
          columns={3}
          facts={[
            { term: 'Tracing', value: feature(data.features?.tracing) },
            { term: 'Metrics', value: feature(data.features?.metrics) },
            { term: 'Access log', value: data.features?.accessLog ? 'On' : 'Off' },
          ]}
        />
      </Block>
      <Block title="Providers" icon={Boxes}>
        {data.providers?.length ? (
          <ul aria-label="Providers" className="flex flex-wrap gap-2">
            {data.providers.map((provider) => (
              <li key={provider}>
                <Token>{provider}</Token>
              </li>
            ))}
          </ul>
        ) : (
          <Text color="subtle">Traefik reports no providers.</Text>
        )}
      </Block>
    </div>
  )
}

/**
 * Traefik's overview: one table of how its routers, services and middlewares
 * stand, then its features and providers. Until the overview arrives, or when
 * it cannot be read, one Traefik block says so.
 */
export function TraefikOverviewBlocks({ overview }: { overview: UseQueryResult<TraefikOverview> }) {
  if (!overview.isSuccess) {
    return (
      <Section title="Traefik" icon={Network} query={overview} label="Traefik's overview">
        {() => null}
      </Section>
    )
  }
  return (
    <>
      <HealthBlock data={overview.data} />
      <SetupBlocks data={overview.data} />
    </>
  )
}
