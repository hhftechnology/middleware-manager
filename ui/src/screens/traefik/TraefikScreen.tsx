import { useQuery } from '@tanstack/react-query'
import { useParams } from 'react-router'

import { keys } from '@/api/keys'
import {
  traefikApi,
  type TraefikEntrypoint,
  type TraefikMiddleware,
  type TraefikRouter,
  type TraefikService,
} from '@/api/traefik'
import { RoutedTabs } from '@/components/RoutedTabs'
import { Screen } from '@/components/Screen'
import { Badge } from '@/design-system/components/Badge'
import { pixel, proportional, type TableColumn } from '@/design-system/components/Table'
import { Text } from '@/design-system/components/Text'
import { readTab, type TabName } from '@/lib/tabs'

import { LiveList, StatusBadge } from './LiveList'

const TRAEFIK_TABS = [
  { value: 'routers', label: 'Routers' },
  { value: 'services', label: 'Services' },
  { value: 'middlewares', label: 'Middlewares' },
  { value: 'entrypoints', label: 'Entry points' },
] as const satisfies readonly TabName[]

const mono = (value: string | undefined) => (
  <Text size="sm" mono>
    {value || '—'}
  </Text>
)

const ROUTER_COLUMNS: TableColumn<TraefikRouter>[] = [
  { key: 'name', header: 'Router', width: proportional(2, 200), renderCell: (r) => mono(r.name) },
  { key: 'rule', header: 'Rule', width: proportional(3, 240), sortable: false, renderCell: (r) => mono(r.rule) },
  {
    key: 'middlewares',
    header: 'Middlewares',
    width: proportional(2, 200),
    sortable: false,
    renderCell: (r) => mono(r.middlewares?.join(', ')),
  },
  { key: 'service', header: 'Service', width: proportional(2, 180), renderCell: (r) => mono(r.service) },
  { key: 'status', header: 'Status', width: pixel(120), renderCell: (r) => <StatusBadge status={r.status} /> },
]

const SERVICE_COLUMNS: TableColumn<TraefikService>[] = [
  { key: 'name', header: 'Service', renderCell: (s) => mono(s.name) },
  { key: 'type', header: 'Type' },
  { key: 'provider', header: 'Provider' },
  { key: 'status', header: 'Status', renderCell: (s) => <StatusBadge status={s.status} /> },
]

const MIDDLEWARE_COLUMNS: TableColumn<TraefikMiddleware>[] = [
  { key: 'name', header: 'Middleware', renderCell: (m) => mono(m.name) },
  { key: 'type', header: 'Type' },
  { key: 'provider', header: 'Provider' },
  { key: 'status', header: 'Status', renderCell: (m) => <StatusBadge status={m.status} /> },
]

const ENTRYPOINT_COLUMNS: TableColumn<TraefikEntrypoint>[] = [
  { key: 'name', header: 'Entry point', renderCell: (e) => mono(e.name) },
  { key: 'address', header: 'Address', renderCell: (e) => mono(e.address) },
]

function TraefikVersion() {
  const version = useQuery({ queryKey: keys.traefik.part('version'), queryFn: traefikApi.version })
  if (!version.data) return null
  return <Badge color="neutral">Traefik {version.data.version}</Badge>
}

/** What Traefik is running right now, as its own API reports it. Read only. */
export function TraefikScreen() {
  const { tab } = useParams()
  return (
    <Screen title="Traefik live view" actions={<TraefikVersion />}>
      <RoutedTabs
        label="Traefik objects"
        crowded
        current={readTab(TRAEFIK_TABS, tab)}
        pathFor={(next) => `/traefik/${next}`}
        tabs={[
          {
            ...TRAEFIK_TABS[0],
            content: (
              <LiveList
                part="routers"
                label="routers"
                idKey="name"
                fetch={traefikApi.routers}
                columns={ROUTER_COLUMNS}
                searchable={(r) => [r.name, r.rule, r.service, r.provider, ...(r.middlewares ?? [])]}
              />
            ),
          },
          {
            ...TRAEFIK_TABS[1],
            content: (
              <LiveList
                part="services"
                label="services"
                idKey="name"
                fetch={traefikApi.services}
                columns={SERVICE_COLUMNS}
                searchable={(s) => [s.name, s.type, s.provider]}
              />
            ),
          },
          {
            ...TRAEFIK_TABS[2],
            content: (
              <LiveList
                part="middlewares"
                label="middlewares"
                idKey="name"
                fetch={traefikApi.middlewares}
                columns={MIDDLEWARE_COLUMNS}
                searchable={(m) => [m.name, m.type, m.provider]}
              />
            ),
          },
          {
            ...TRAEFIK_TABS[3],
            content: (
              <LiveList
                part="entrypoints"
                label="entry points"
                idKey="name"
                fetch={traefikApi.entrypoints}
                columns={ENTRYPOINT_COLUMNS}
                searchable={(e) => [e.name, e.address]}
              />
            ),
          },
        ]}
      />
    </Screen>
  )
}
