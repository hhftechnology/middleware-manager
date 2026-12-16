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
import { matchesQuery, readStatusFilter } from '@/lib/resources'

import { ResourcesTable } from './ResourcesTable'

const FILTER_LABELS: Record<ResourceStatusFilter, string> = { active: 'Active', disabled: 'Disabled', all: 'All' }

/** Every router Pangolin publishes, with what Middleware Manager adds to each. */
export function ResourcesScreen() {
  const [params, setParams] = useSearchParams()
  const status = readStatusFilter(params.get('status'))
  const [query, setQuery] = useState('')
  const resources = useQuery({ queryKey: keys.resources.list(status), queryFn: () => resourcesApi.list(status) })
  const disabled = useQuery({ queryKey: keys.resources.list('disabled'), queryFn: () => resourcesApi.list('disabled') })
  const client = useQueryClient()
  const toast = Toast.useToast()

  const removeDisabled = useMutation({
    mutationFn: () => resourcesApi.removeDisabled((disabled.data ?? []).map((resource) => resource.id)),
    onSuccess: async (result) => {
      await client.invalidateQueries({ queryKey: keys.resources.all })
      const noun = result.deleted === 1 ? 'resource' : 'resources'
      toast.add({ type: 'success', title: `Deleted ${result.deleted} disabled ${noun}` })
    },
  })

  const disabledCount = disabled.data?.length ?? 0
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
            description="These routers are gone from Pangolin. Deleting them removes the middlewares and settings Middleware Manager kept for them. This cannot be undone."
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
          className="sm:max-w-80"
        />
      </div>
      <QueryState query={resources} label="resources" rows={5}>
        {(data) => (
          <ResourcesTable
            resources={data.filter((resource) => matchesQuery(resource, query))}
            filtered={query.trim() !== ''}
          />
        )}
      </QueryState>
    </Screen>
  )
}
