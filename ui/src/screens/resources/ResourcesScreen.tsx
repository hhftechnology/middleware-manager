import { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Trash2 } from 'lucide-react'
import { useSearchParams } from 'react-router'

import { keys } from '@/api/keys'
import { resourcesApi, type ResourceStatusFilter } from '@/api/resources'
import { ConfirmAction } from '@/components/ConfirmAction'
import { QueryState } from '@/components/QueryState'
import { Screen } from '@/components/Screen'
import { Button } from '@/design-system/components/Button'
import { Input } from '@/design-system/components/Input'
import { SegmentedControl } from '@/design-system/components/SegmentedControl'
import { Toast } from '@/design-system/components/Toast'
import { readStatusFilter } from '@/lib/resources'
import { dormantGatewayRouters, logicalResources, matchesLogical } from '@/lib/resourceGroups'
import { width } from '@/lib/widths'

import { ResourcesTable } from './ResourcesTable'

const FILTER_LABELS: Record<ResourceStatusFilter, string> = { active: 'Active', disabled: 'Disabled', all: 'All' }

/**
 * Every resource Pangolin publishes, with what Middleware Manager adds to it.
 * A browser gateway is one row that opens to its routers.
 */
export function ResourcesScreen() {
  const [params, setParams] = useSearchParams()
  const status = readStatusFilter(params.get('status'))
  const [query, setQuery] = useState('')
  const resources = useQuery({ queryKey: keys.resources.list(status), queryFn: () => resourcesApi.list(status) })
  const disabled = useQuery({ queryKey: keys.resources.list('disabled'), queryFn: () => resourcesApi.list('disabled') })
  const active = useQuery({ queryKey: keys.resources.list('active'), queryFn: () => resourcesApi.list('active') })
  const client = useQueryClient()
  const toast = Toast.useToast()

  // A gateway in maintenance mode has its usual routers disabled until it
  // comes back. Those keep their middlewares: deleting disabled resources
  // leaves them out, and each can still be deleted on its own page.
  const dormant = dormantGatewayRouters(disabled.data ?? [], active.data ?? [])
  const gone = (disabled.data ?? []).filter((resource) => !dormant.includes(resource))
  const removeDisabled = useMutation({
    mutationFn: () => resourcesApi.removeDisabled(gone.map((resource) => resource.id)),
    onSuccess: async (result) => {
      await client.invalidateQueries({ queryKey: keys.resources.all })
      const noun = result.deleted === 1 ? 'resource' : 'resources'
      const kept = result.kept_dormant?.length ?? 0
      toast.add({
        type: 'success',
        title: `Deleted ${result.deleted} disabled ${noun}`,
        description: kept > 0 ? `Kept ${kept} ${kept === 1 ? 'router' : 'routers'} of a gateway in maintenance mode.` : undefined,
      })
    },
  })

  const disabledRouters = gone.length
  const disabledCount = logicalResources(gone).length
  const dormantCount = dormant.length
  const setStatus = (value: unknown) => {
    const next = readStatusFilter(typeof value === 'string' ? value : null)
    setParams(next === 'active' ? {} : { status: next }, { replace: true })
  }

  return (
    <Screen
      title="Resources"
      actions={
        disabledCount > 0 ? (
          <ConfirmAction
            trigger={
              <Button appearance="secondary" startIcon={Trash2}>
                Delete disabled
              </Button>
            }
            title={`Delete ${disabledCount} disabled ${disabledCount === 1 ? 'resource' : 'resources'}?`}
            description={
              `Their ${disabledRouters === 1 ? 'router is' : `${disabledRouters} routers are`} gone from Pangolin. Deleting them removes the middlewares and settings Middleware Manager kept for them. This cannot be undone.` +
              (dormantCount > 0
                ? ` ${dormantCount} disabled ${dormantCount === 1 ? 'router belongs' : 'routers belong'} to a browser gateway in maintenance mode and ${dormantCount === 1 ? 'is' : 'are'} kept, because Pangolin brings ${dormantCount === 1 ? 'it' : 'them'} back with ${dormantCount === 1 ? 'its' : 'their'} middlewares.`
                : '')
            }
            actionLabel="Delete disabled resources"
            onConfirm={() => removeDisabled.mutateAsync()}
          />
        ) : null
      }
    >
      <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
        <SegmentedControl aria-label="Which resources" value={status} onValueChange={setStatus}>
          {(['active', 'disabled', 'all'] as const).map((filter) => (
            <SegmentedControl.Item key={filter} value={filter}>
              {FILTER_LABELS[filter]}
            </SegmentedControl.Item>
          ))}
        </SegmentedControl>
        <Input
          type="search"
          aria-label="Filter by host or router"
          placeholder="Filter by host or router"
          value={query}
          onValueChange={(value) => setQuery(value)}
          className={width.name}
        />
      </div>
      <QueryState query={resources} label="resources" rows={5}>
        {(data) => (
          <ResourcesTable
            resources={logicalResources(data).filter((resource) => matchesLogical(resource, query))}
            filtered={query.trim() !== ''}
          />
        )}
      </QueryState>
    </Screen>
  )
}
