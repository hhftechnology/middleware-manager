import type { ReactNode } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Trash2 } from 'lucide-react'
import { useNavigate, useParams } from 'react-router'

import { keys } from '@/api/keys'
import { resourcesApi, type Resource } from '@/api/resources'
import { resourcePath } from '@/app/routes'
import { ConfirmAction } from '@/components/ConfirmAction'
import { QueryState } from '@/components/QueryState'
import { RoutedTabs } from '@/components/RoutedTabs'
import { Crumb } from '@/components/RouterLinks'
import { Screen } from '@/components/Screen'
import { Badge } from '@/design-system/components/Badge'
import { Breadcrumbs } from '@/design-system/components/Breadcrumbs'
import { Button } from '@/design-system/components/Button'
import { Text } from '@/design-system/components/Text'
import { resourceName } from '@/lib/resources'
import { GATEWAY_KIND, gatewayRoleLabel } from '@/lib/resourceGroups'
import { readTab, type TabName } from '@/lib/tabs'

import { ProxyWarnings } from '../shared/ProxyWarnings'
import { useChange } from '../shared/useChange'
import { MiddlewaresTab } from './MiddlewaresTab'
import { RouterTab } from './RouterTab'
import { SecurityTab } from './SecurityTab'
import { ServiceTab } from './ServiceTab'

export const RESOURCE_TABS = [
  { value: 'middlewares', label: 'Middlewares' },
  { value: 'service', label: 'Service' },
  { value: 'router', label: 'Router' },
  { value: 'security', label: 'Security' },
] as const satisfies readonly TabName[]
export type ResourceTab = (typeof RESOURCE_TABS)[number]['value']

/** One resource: what runs in front of it, where it sends traffic, and how it is protected. */
export function ResourceScreen() {
  const { id = '', tab } = useParams()
  const resource = useQuery({ queryKey: keys.resources.one(id), queryFn: () => resourcesApi.get(id) })
  const name = resource.data ? resourceName(resource.data) : 'Resource'

  return (
    <Screen
      title={name}
      layout="column"
      trail={
        <Breadcrumbs>
          <Crumb to="/resources">Resources</Crumb>
          <Crumb>{name}</Crumb>
        </Breadcrumbs>
      }
      actions={resource.data?.status === 'disabled' ? <DeleteResource resource={resource.data} /> : null}
    >
      <QueryState query={resource} label="this resource" rows={4}>
        {(data) => <ResourceBody resource={data} tab={readTab(RESOURCE_TABS, tab)} />}
      </QueryState>
    </Screen>
  )
}

function ResourceBody({ resource, tab }: { resource: Resource; tab: ResourceTab }) {
  const content: Record<ResourceTab, ReactNode> = {
    middlewares: <MiddlewaresTab resource={resource} />,
    service: <ServiceTab resource={resource} />,
    router: <RouterTab resource={resource} />,
    security: <SecurityTab resource={resource} />,
  }
  return (
    <>
      <div className="flex flex-wrap items-center gap-2">
        <Badge color={resource.status === 'active' ? 'green' : 'neutral'}>
          {resource.status === 'active' ? 'Active' : 'Disabled'}
        </Badge>
        {resource.group_kind === GATEWAY_KIND ? (
          <Badge color="sky">Browser gateway: {gatewayRoleLabel(resource.group_role) || 'router'}</Badge>
        ) : null}
        <Text size="sm" color="subtle" mono>
          {resource.pangolin_router_id}
        </Text>
      </div>
      <ProxyWarnings resourceId={resource.id} />
      <RoutedTabs
        label="Resource settings"
        tabs={RESOURCE_TABS.map((item) => ({ ...item, content: content[item.value] }))}
        current={tab}
        pathFor={(next) => resourcePath(resource.id, next)}
      />
    </>
  )
}

function DeleteResource({ resource }: { resource: Resource }) {
  const navigate = useNavigate()
  const name = resourceName(resource)
  const remove = useChange(() => resourcesApi.remove(resource.id), {
    invalidate: [keys.resources.all],
    forget: [
      keys.resources.one(resource.id),
      keys.resources.external(resource.id),
      keys.resources.service(resource.id),
    ],
    success: `Deleted ${name}`,
  })
  return (
    <ConfirmAction
      trigger={
        <Button appearance="secondary" startIcon={Trash2}>
          Delete resource
        </Button>
      }
      title={`Delete ${name}?`}
      description="Pangolin no longer publishes this router. Deleting it removes the middlewares and settings Middleware Manager kept for it. This cannot be undone."
      actionLabel="Delete resource"
      onConfirm={async () => {
        await remove.mutateAsync(undefined)
        void navigate('/resources?status=disabled')
      }}
    />
  )
}
