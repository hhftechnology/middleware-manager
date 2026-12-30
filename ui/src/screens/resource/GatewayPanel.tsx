import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { MonitorSmartphone } from 'lucide-react'

import { keys } from '@/api/keys'
import { middlewaresApi } from '@/api/middlewares'
import { gatewaysApi, resourcesApi, type GatewayChange, type GatewayTarget, type Resource } from '@/api/resources'
import { traefikApi } from '@/api/traefik'
import { resourcePath } from '@/app/routes'
import { ChangeError } from '@/components/ChangeError'
import { ConfirmAction } from '@/components/ConfirmAction'
import { InlineFields } from '@/components/InlineFields'
import { LoadError, LoadingRows } from '@/components/QueryState'
import { AppLink } from '@/components/RouterLinks'
import { Button } from '@/design-system/components/Button'
import { ContentBlock } from '@/design-system/components/ContentBlock'
import { Field } from '@/design-system/components/Field'
import { Form } from '@/design-system/components/Form'
import { NumberInput } from '@/design-system/components/NumberInput'
import { Select } from '@/design-system/components/Select'
import { Table, type TableColumn } from '@/design-system/components/Table'
import { Text } from '@/design-system/components/Text'
import { middlewareCount } from '@/lib/resources'
import { width } from '@/lib/widths'
import {
  GATEWAY_KIND,
  gatewayIdOf,
  gatewayMiddlewares,
  gatewayRoleLabel,
  roleOrder,
  logicalResources,
  type GatewayMiddleware,
} from '@/lib/resourceGroups'

import { useChange } from '../shared/useChange'
import { DEFAULT_PRIORITY } from './AttachedMiddlewares'

/** "Gateway page and SSH connection", for the routers a change names. */
export function routerList(routers: readonly { role: string }[]): string {
  const names = routers
    .toSorted((a, b) => roleOrder(a.role) - roleOrder(b.role))
    .map((router) => gatewayRoleLabel(router.role) || 'another router')
  if (names.length <= 1) return names.join('')
  return `${names.slice(0, -1).join(', ')} and ${names.at(-1)}`
}

/** What a change did, for its toast. */
function summary(verb: 'Added' | 'Removed', name: string, change: GatewayChange): string {
  const count = change.changed.length
  return `${verb} ${name} ${verb === 'Added' ? 'to' : 'from'} ${count} ${count === 1 ? 'router' : 'routers'}`
}

/**
 * Shown on a router of a Pangolin browser gateway. Pangolin serves one gateway
 * as several routers, and a middleware on one of them does not cover the
 * others, so this lists them, says which middlewares are not on all of them,
 * and lets a person apply or remove one on every router at once. Assignment on
 * this router alone, further down, is unchanged.
 */
export function GatewayPanel({ resource }: { resource: Resource }) {
  const all = useQuery({ queryKey: keys.resources.list('all'), queryFn: () => resourcesApi.list('all') })
  const gatewayId = gatewayIdOf(resource.group_key)
  if (resource.group_kind !== GATEWAY_KIND || gatewayId === 0) return null

  // Until every router of the gateway is read, the panel would show this
  // router alone and offer to change "every" router from it.
  if (all.isPending || all.isError) {
    return (
      <ContentBlock headingLevel={2}>
        <ContentBlock.Header icon={MonitorSmartphone}>Browser gateway</ContentBlock.Header>
        <ContentBlock.Content>
          {all.isPending ? (
            <LoadingRows label="this gateway's routers" />
          ) : (
            <LoadError label="this gateway's routers" error={all.error} onRetry={() => void all.refetch()} />
          )}
        </ContentBlock.Content>
      </ContentBlock>
    )
  }

  const gateway = logicalResources(all.data).find(
    (item) => item.gatewayId === gatewayId && item.status === resource.status,
  )
  const routers = gateway?.routers ?? [resource]
  const active = resource.status === 'active'

  const columns: TableColumn<Resource>[] = [
    {
      key: 'group_role',
      header: 'Router',
      renderCell: (router) =>
        router.id === resource.id ? (
          <span>
            {gatewayRoleLabel(router.group_role) || router.pangolin_router_id} <Text render={<span />} size="sm" color="subtle">(this router)</Text>
          </span>
        ) : (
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
    <ContentBlock headingLevel={2}>
      <ContentBlock.Header icon={MonitorSmartphone}>Browser gateway</ContentBlock.Header>
      <ContentBlock.Content>
        <Text size="sm" color="subtle">
          Pangolin serves this gateway as {routers.length} {routers.length === 1 ? 'router' : 'routers'}. A middleware
          added further down runs on this router only. To cover the whole gateway, including its connection path, apply
          it to every router.
        </Text>
        <Table<Resource> label="Routers of this gateway" idKey="id" columns={columns} data={routers} />
        <GatewayCoverage gatewayId={gatewayId} routers={routers} active={active} />
        {active ? <ApplyToEveryRouter gatewayId={gatewayId} /> : null}
      </ContentBlock.Content>
    </ContentBlock>
  )
}

/** Said when the gateway is no longer what the person was shown, so nothing was changed. */
export const GATEWAY_CHANGED =
  'This gateway changed since it was shown here, so nothing was changed. The list is up to date again; look at it and try once more.'

/** Whether a preview names exactly these routers. */
function sameRouters(changed: GatewayChange['changed'], routers: readonly Resource[]): boolean {
  const want = routers.map((router) => router.id).toSorted()
  const got = changed.map((router) => router.resource_id).toSorted()
  return want.length === got.length && want.every((id, index) => id === got[index])
}

/**
 * The routers a fill covers: the ones it changes, and the ones it skips
 * because their entry point already adds the middleware. The table counts
 * only a router's own assignments, so both are what it shows as missing.
 */
function covered(preview: GatewayChange): GatewayChange['changed'] {
  return [...preview.changed, ...preview.skipped.filter((router) => router.reason === 'entrypoint')]
}

function GatewayCoverage({ gatewayId, routers, active }: { gatewayId: number; routers: Resource[]; active: boolean }) {
  const client = useQueryClient()
  const coverage = gatewayMiddlewares(routers)
  const invalidate = [keys.resources.all, keys.system.proxyStatus]
  // The table is the preview: the change is made only if the server still
  // gives the routers the table names, and is sent with that answer's
  // revision so the server refuses it if anything moves in between.
  const stale = async () => {
    // The status is refreshed without waiting, as after a change.
    void client.invalidateQueries({ queryKey: keys.system.proxyStatus })
    await client.invalidateQueries({ queryKey: keys.resources.all })
    throw new Error(GATEWAY_CHANGED)
  }
  const fill = useChange(
    async (entry: GatewayMiddleware) => {
      const preview = await gatewaysApi.assign(gatewayId, entry.target, entry.priority, { dryRun: true })
      if (!sameRouters(covered(preview), entry.missing)) return stale()
      return gatewaysApi.assign(gatewayId, entry.target, entry.priority, { revision: preview.revision })
    },
    { invalidate, success: (entry, change) => summary('Added', entry.name, change) },
  )
  const removeAll = useChange(
    async (entry: GatewayMiddleware) => {
      const preview = await gatewaysApi.remove(gatewayId, entry.target, { dryRun: true })
      if (!sameRouters(preview.changed, entry.on)) return stale()
      return gatewaysApi.remove(gatewayId, entry.target, { revision: preview.revision })
    },
    { invalidate, success: (entry, change) => summary('Removed', entry.name, change) },
  )

  const columns: TableColumn<GatewayMiddleware>[] = [
    { key: 'name', header: 'Middleware' },
    {
      key: 'on',
      header: 'Runs on',
      sortable: false,
      renderCell: (entry) =>
        entry.missing.length === 0
          ? `Every router (${entry.on.length})`
          : `${entry.on.length} of ${routers.length}: not on ${routerList(entry.missing.map((router) => ({ role: router.group_role })))}`,
    },
  ]
  if (active) {
    columns.push({
      key: 'actions',
      header: <span className="sr-only">Actions</span>,
      align: 'right',
      sortable: false,
      renderCell: (entry) => (
        <span className="inline-flex flex-wrap justify-end gap-2">
          {entry.missing.length > 0 ? (
            <Button
              appearance="secondary"
              size="small"
              disabled={fill.isPending}
              aria-label={`Add ${entry.name} to ${routerList(entry.missing.map((router) => ({ role: router.group_role })))}`}
              onClick={() => fill.mutate(entry)}
            >
              Add to the other routers
            </Button>
          ) : null}
          <ConfirmAction
            trigger={
              <Button appearance="ghost" size="small" aria-label={`Remove ${entry.name} from every router`}>
                Remove from every router
              </Button>
            }
            title={`Remove ${entry.name} from this gateway?`}
            description={`It comes off ${routerList(entry.on.map((router) => ({ role: router.group_role })))}. Each router keeps its other middlewares.`}
            actionLabel={`Remove from ${entry.on.length} ${entry.on.length === 1 ? 'router' : 'routers'}`}
            onConfirm={() => removeAll.mutateAsync(entry)}
          />
        </span>
      ),
    })
  }

  if (coverage.length === 0) return null
  return (
    <>
      <ChangeError error={fill.error ?? removeAll.error} />
      <Table<GatewayMiddleware>
        label="Middlewares across this gateway"
        caption={
          <Text size="sm" weight="semibold">
            Middlewares across this gateway
          </Text>
        }
        idKey="key"
        columns={columns}
        data={coverage}
      />
    </>
  )
}

/** A choice in the apply form: a middleware made here, or one Traefik has from another provider. */
interface ApplyChoice {
  value: string
  label: string
  target: GatewayTarget
}

function ApplyToEveryRouter({ gatewayId }: { gatewayId: number }) {
  const client = useQueryClient()
  const middlewares = useQuery({ queryKey: keys.middlewares.all, queryFn: middlewaresApi.list })
  const traefik = useQuery({ queryKey: keys.traefik.part('middlewares'), queryFn: traefikApi.middlewares })
  const [choice, setChoice] = useState<string | null>(null)
  const [priority, setPriority] = useState<number | null>(DEFAULT_PRIORITY)
  const effectivePriority = priority ?? DEFAULT_PRIORITY
  const choices: ApplyChoice[] = [
    ...(middlewares.data ?? []).map((middleware) => ({
      value: `manager:${middleware.id}`,
      label: middleware.name,
      target: { kind: 'manager', id: middleware.id } as const,
    })),
    // Another provider's middlewares as Traefik has them loaded, such as
    // crowdsec@file. This service's own (@http) are listed above by name.
    ...(traefik.data ?? [])
      .filter((middleware) => middleware.provider !== 'internal' && middleware.provider !== 'http')
      .map((middleware) => middleware.name)
      .toSorted((a, b) => a.localeCompare(b))
      .map((name) => ({ value: `external:${name}`, label: name, target: { kind: 'external', name } as const })),
  ]
  const picked = choices.find((item) => item.value === choice)
  const previewKey = ['gateway-preview', gatewayId, choice, effectivePriority]
  const preview = useQuery({
    queryKey: previewKey,
    // Outside the resources key, so a change does not ask for a preview again.
    queryFn: () => gatewaysApi.assign(gatewayId, picked?.target ?? { kind: 'manager', id: '' }, effectivePriority, { dryRun: true }),
    enabled: picked !== undefined,
  })
  const apply = useChange(
    async (args: { target: GatewayTarget; name: string; priority: number; revision: string }) => {
      try {
        return await gatewaysApi.assign(gatewayId, args.target, args.priority, { revision: args.revision })
      } catch (error) {
        // A refused change leaves the preview stale: show the gateway as it is now.
        await client.invalidateQueries({ queryKey: ['gateway-preview', gatewayId] })
        throw error
      }
    },
    { invalidate: [keys.resources.all, keys.system.proxyStatus], success: (args, change) => summary('Added', args.name, change) },
  )
  const changes = preview.data?.changed ?? []
  const already = (preview.data?.skipped ?? []).filter((router) => router.reason === 'already_assigned')
  const onEntrypoint = (preview.data?.skipped ?? []).filter((router) => router.reason === 'entrypoint')

  return (
    <Form
      aria-label="Apply a middleware to every router of this gateway"
      onSubmit={(event) => {
        event.preventDefault()
        if (!picked || !preview.data) return
        apply.mutate(
          { target: picked.target, name: picked.label, priority: effectivePriority, revision: preview.data.revision },
          {
            onSuccess: () => {
              setChoice(null)
              // A preview is only true until something changes.
              client.removeQueries({ queryKey: ['gateway-preview', gatewayId] })
            },
          },
        )
      }}
    >
      <ChangeError error={apply.error ?? preview.error} />
      <InlineFields
        action={
          <Button type="submit" appearance="secondary" disabled={apply.isPending || !picked || !preview.data || changes.length === 0}>
            {changes.length > 0 ? `Apply to ${changes.length} ${changes.length === 1 ? 'router' : 'routers'}` : 'Apply to every router'}
          </Button>
        }
      >
        <Field
          name="gateway-middleware"
          label="Middleware for every router"
          description="Made here, or loaded in Traefik from another provider, such as crowdsec@file."
          nativeLabel={false}
        >
          <Select
            className={width.name}
            placeholder="Choose a middleware"
            value={choice}
            onValueChange={(value) => setChoice(typeof value === 'string' ? value : null)}
            required
          >
            {choices.map((item) => (
              <Select.Item key={item.value} value={item.value}>
                {item.label}
              </Select.Item>
            ))}
          </Select>
        </Field>
        <Field name="gateway-priority" label="Priority" description="Higher runs first.">
          <NumberInput
            className={width.number}
            min={1}
            max={1000}
            value={priority}
            onValueChange={(value) => setPriority(value)}
          />
        </Field>
      </InlineFields>
      {picked && preview.data ? (
        <Text size="sm" color="subtle" aria-live="polite">
          {changes.length > 0 ? `Adds ${picked.label} to ${routerList(changes)}.` : `${picked.label} is already on every router.`}
          {changes.length > 0 && already.length > 0 ? ` Already on ${routerList(already)}, which keeps its priority.` : ''}
          {onEntrypoint.length > 0 ? ` Left off ${routerList(onEntrypoint)}, whose entry points already add it.` : ''}
        </Text>
      ) : null}
    </Form>
  )
}
