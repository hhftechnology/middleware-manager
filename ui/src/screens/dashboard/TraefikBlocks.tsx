import type { UseQueryResult } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { Boxes, DoorOpen, Network, ToggleRight } from 'lucide-react'
import type { LucideIcon } from 'lucide-react'

import type { TraefikEntrypoint, TraefikOverview } from '@/api/traefik'
import { QueryState } from '@/components/QueryState'
import { AppLink } from '@/components/RouterLinks'
import { Card } from '@/design-system/components/Card'
import { ContentBlock } from '@/design-system/components/ContentBlock'
import { Text } from '@/design-system/components/Text'
import { cn } from '@/design-system/lib/cn'

import { StatusCard } from './StatusCard'

const GRID = 'grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3'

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

/** A small card holding one name and what goes with it. */
function NamedCard({ name, value, mono }: { name: string; value: string; mono?: boolean }) {
  return (
    <Card>
      <Text size="sm" color="subtle">
        {name}
      </Text>
      <Text weight="semibold" mono={mono}>
        {value}
      </Text>
    </Card>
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
          <div className={cn(GRID, 'lg:grid-cols-4')}>
            {data.map((entrypoint) => (
              <NamedCard key={entrypoint.name} name={entrypoint.name} value={entrypoint.address} mono />
            ))}
          </div>
        )
      }
    </Section>
  )
}

type Protocol = 'http' | 'tcp' | 'udp'

const PROTOCOL_NAME: Record<Protocol, string> = { http: 'HTTP', tcp: 'TCP', udp: 'UDP' }

/** UDP has no middlewares in Traefik, so its block has two cards. */
const KINDS: Record<Protocol, ('routers' | 'services' | 'middlewares')[]> = {
  http: ['routers', 'services', 'middlewares'],
  tcp: ['routers', 'services', 'middlewares'],
  udp: ['routers', 'services'],
}

const KIND_TITLE = { routers: 'Routers', services: 'Services', middlewares: 'Middlewares' }

/** How Traefik's routers, services and middlewares for one protocol stand. */
function ProtocolBlock({ protocol, data }: { protocol: Protocol; data: TraefikOverview }) {
  const name = PROTOCOL_NAME[protocol]
  return (
    <Block title={name} icon={Network}>
      <div className={GRID}>
        {KINDS[protocol].map((kind) => (
          <StatusCard
            key={kind}
            title={KIND_TITLE[kind]}
            noun={`${name} ${kind}`}
            counts={data[protocol][kind]}
            to={`/traefik/${kind}`}
          />
        ))}
      </div>
    </Block>
  )
}

/** "Prometheus", or "Off" when Traefik names nothing. */
function feature(value: string | undefined): string {
  return value ? value.charAt(0).toUpperCase() + value.slice(1) : 'Off'
}

/** Which of Traefik's optional features are on, as its own dashboard lists them. */
function FeaturesBlock({ data }: { data: TraefikOverview }) {
  return (
    <Block title="Features" icon={ToggleRight}>
      <div className={GRID}>
        <NamedCard name="Tracing" value={feature(data.features?.tracing)} />
        <NamedCard name="Metrics" value={feature(data.features?.metrics)} />
        <NamedCard name="Access log" value={data.features?.accessLog ? 'On' : 'Off'} />
      </div>
    </Block>
  )
}

/** Where Traefik reads its configuration from. */
function ProvidersBlock({ data }: { data: TraefikOverview }) {
  return (
    <Block title="Providers" icon={Boxes}>
      {data.providers?.length ? (
        <ul aria-label="Providers" className={GRID}>
          {data.providers.map((provider) => (
            <li key={provider}>
              <Card>
                <Text weight="semibold">{provider}</Text>
              </Card>
            </li>
          ))}
        </ul>
      ) : (
        <Text color="subtle">Traefik reports no providers.</Text>
      )}
    </Block>
  )
}

/**
 * Traefik's overview as its own dashboard lays it out: a block per protocol,
 * then its features and providers. Until the overview arrives, or when it
 * cannot be read, one Traefik block says so, rather than five saying the same.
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
      <ProtocolBlock protocol="http" data={overview.data} />
      <ProtocolBlock protocol="tcp" data={overview.data} />
      <ProtocolBlock protocol="udp" data={overview.data} />
      <FeaturesBlock data={overview.data} />
      <ProvidersBlock data={overview.data} />
    </>
  )
}
