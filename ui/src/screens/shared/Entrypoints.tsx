import { useQuery } from '@tanstack/react-query'
import { DoorOpen } from 'lucide-react'

import { keys } from '@/api/keys'
import { systemApi, type EntrypointMiddleware, type EntrypointStatus } from '@/api/system'
import { Badge } from '@/design-system/components/Badge'
import { Banner } from '@/design-system/components/Banner'
import { Code } from '@/design-system/components/Code'
import { ContentBlock } from '@/design-system/components/ContentBlock'
import { Table, type TableColumn } from '@/design-system/components/Table'
import { Text } from '@/design-system/components/Text'

/** The entry points a resource's router listens on, from its comma-separated field. */
export function resourceEntrypoints(entrypoints: string): string[] {
  return entrypoints
    .split(',')
    .map((name) => name.trim())
    .filter((name) => name !== '')
}

/** The middlewares the given entry points add, each once, with the entry point that adds it. */
export function addedBy(
  status: EntrypointStatus | undefined,
  entrypoints: string[],
): (EntrypointMiddleware & { entrypoint: string })[] {
  const out: (EntrypointMiddleware & { entrypoint: string })[] = []
  for (const name of entrypoints) {
    for (const middleware of status?.entrypoints.find((entry) => entry.name === name)?.middlewares ?? []) {
      if (!out.some((seen) => seen.ref === middleware.ref)) out.push({ ...middleware, entrypoint: name })
    }
  }
  return out
}

const STATUS: Record<string, { label: string; color: 'green' | 'red' | 'neutral' | 'amber' }> = {
  enabled: { label: 'Working', color: 'green' },
  missing: { label: 'Traefik does not have it', color: 'red' },
  error: { label: 'Not working', color: 'red' },
  unknown: { label: 'Not checked', color: 'neutral' },
}

/** The status shown for a middleware: Traefik's own, unless it only says the middleware loaded. */
function shownStatus(middleware: EntrypointMiddleware) {
  if (middleware.status === 'enabled' && middleware.backend === 'unchecked') {
    return { label: 'Loaded, backend not checked', color: 'neutral' as const }
  }
  return STATUS[middleware.status] ?? STATUS.unknown
}

const SOURCE: Record<string, string> = {
  traefik_api: "Read from Traefik's API.",
  static_file:
    "Read from Traefik's static configuration file, because Traefik's API did not answer. Nothing assigned here is left off on what the file says alone.",
}

/**
 * The middlewares Traefik's static configuration puts on the entry points this
 * resource's router listens on. Traefik runs them first on every router there,
 * so they protect this resource without being assigned here, and the same one
 * assigned again would run twice.
 */
export function EntrypointMiddlewares({ entrypoints }: { entrypoints: string }) {
  const status = useQuery({ queryKey: keys.system.proxyStatus, queryFn: systemApi.proxyStatus })
  const added = addedBy(status.data?.entrypoints, resourceEntrypoints(entrypoints))
  if (added.length === 0) return null

  const columns: TableColumn<(typeof added)[number]>[] = [
    {
      key: 'ref',
      header: 'Middleware',
      renderCell: (middleware) => (
        <Text size="sm" mono>
          {middleware.ref}
        </Text>
      ),
    },
    { key: 'entrypoint', header: 'Entry point' },
    { key: 'kind', header: 'Kind', renderCell: (middleware) => middleware.kind || 'Not known' },
    {
      key: 'status',
      header: 'Status',
      renderCell: (middleware) => {
        const shown = shownStatus(middleware)
        return <Badge color={shown.color}>{shown.label}</Badge>
      },
    },
  ]
  return (
    <ContentBlock headingLevel={2}>
      <ContentBlock.Header icon={DoorOpen}>Added by Traefik&apos;s entry point</ContentBlock.Header>
      <ContentBlock.Content>
        <Text size="sm" color="subtle">
          Traefik runs these first on every router of the entry point, this one included. They are set in Traefik&apos;s
          static configuration, not here. The same middleware assigned below is left off only when Traefik confirms that
          every entry point of this router adds it and that it loaded; otherwise it stays, so no entry point loses it.{' '}
          {SOURCE[status.data?.entrypoints.source ?? ''] ?? ''}
        </Text>
        <Table label="Middlewares the entry point adds" idKey="ref" columns={columns} data={added} />
        {added.some((middleware) => middleware.backend === 'unchecked') && (
          <Text size="sm" color="subtle">
            Traefik&apos;s API shows that a plugin or ForwardAuth middleware loaded, not that it reaches the service it
            calls, such as CrowdSec&apos;s LAPI. A CrowdSec bouncer that cannot reach its LAPI refuses requests while it
            still shows here as loaded. Check the bouncer&apos;s last contact with <Code color="secondary">cscli bouncers list</Code> and
            Traefik&apos;s log.
          </Text>
        )}
      </ContentBlock.Content>
    </ContentBlock>
  )
}

/** Problems with the entry points' middlewares, such as crowdsec@file with no file provider. */
export function EntrypointProblems({ entrypoints }: { entrypoints?: string }) {
  const status = useQuery({ queryKey: keys.system.proxyStatus, queryFn: systemApi.proxyStatus })
  const scope = entrypoints === undefined ? null : resourceEntrypoints(entrypoints)
  const problems = (status.data?.entrypoints.problems ?? []).filter(
    (problem) => scope === null || scope.includes(problem.entrypoint),
  )
  if (problems.length === 0) return null
  return (
    <Banner
      type="danger"
      title={problems.length === 1 ? "A problem with Traefik's entry points" : `${problems.length} problems with Traefik's entry points`}
    >
      <ul className="flex flex-col gap-1">
        {problems.map((problem) => (
          <li key={`${problem.code}-${problem.entrypoint}-${problem.middleware}`}>
            <Text size="sm" color="inherit">
              {problem.message}
            </Text>
          </li>
        ))}
      </ul>
    </Banner>
  )
}
