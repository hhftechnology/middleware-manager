import { useQuery } from '@tanstack/react-query'
import { Server } from 'lucide-react'
import { useNavigate, useParams } from 'react-router'

import { keys } from '@/api/keys'
import { servicesApi, type Service } from '@/api/services'
import { servicePath } from '@/app/routes'
import { ConfirmAction } from '@/components/ConfirmAction'
import { JsonView } from '@/components/JsonView'
import { QueryState } from '@/components/QueryState'
import { Crumb } from '@/components/RouterLinks'
import { Screen } from '@/components/Screen'
import { TypedConfigForm } from '@/components/TypedConfigForm'
import { Breadcrumbs } from '@/design-system/components/Breadcrumbs'
import { Button } from '@/design-system/components/Button'
import { ContentBlock } from '@/design-system/components/ContentBlock'
import { Text } from '@/design-system/components/Text'
import { isOwnService } from '@/lib/services'
import { SERVICE_TYPES, serviceTypeLabel } from '@/lib/serviceTypes'
import type { TypedConfig } from '@/lib/typedConfig'

import { useChange } from '../shared/useChange'

const invalidate = [keys.services.all, keys.resources.all, keys.system.proxyStatus]

function Trail({ name }: { name: string }) {
  return (
    <Breadcrumbs>
      <Crumb to="/services">Services</Crumb>
      <Crumb>{name}</Crumb>
    </Breadcrumbs>
  )
}

/** A new service at /services/new, or an existing one at /services/:id. */
export function ServiceEditScreen() {
  const { id } = useParams()
  return id === undefined ? <NewService /> : <ExistingService id={id} />
}

function NewService() {
  const navigate = useNavigate()
  const create = useChange((input: TypedConfig) => servicesApi.create(input), {
    invalidate,
    success: (input) => `${input.name} created`,
  })
  return (
    <Screen title="New service" layout="column" trail={<Trail name="New service" />}>
      <TypedConfigForm
        noun="New service"
        types={SERVICE_TYPES}
        initial={null}
        submitLabel="Create service"
        pending={create.isPending}
        error={create.error}
        onSubmit={(input) =>
          create.mutate(input, { onSuccess: (made) => void navigate(servicePath(made.id), { replace: true }) })
        }
      />
    </Screen>
  )
}

function ExistingService({ id }: { id: string }) {
  const service = useQuery({ queryKey: keys.services.one(id), queryFn: () => servicesApi.get(id) })
  return (
    <QueryState query={service} label="the service" rows={4}>
      {(loaded) =>
        isOwnService(loaded) ? <EditService key={loaded.id} service={loaded} /> : <PangolinService service={loaded} />
      }
    </QueryState>
  )
}

/** A service Pangolin declared: shown so a person can see it, but Pangolin's to change. */
function PangolinService({ service }: { service: Service }) {
  return (
    <Screen title={service.name} layout="column" trail={<Trail name={service.name} />}>
      <ContentBlock headingLevel={2}>
        <ContentBlock.Header icon={Server}>{serviceTypeLabel(service.type)}, set by Pangolin</ContentBlock.Header>
        <ContentBlock.Content>
          <div className="flex flex-col gap-3">
            <Text size="sm" color="subtle">
              Pangolin keeps this service, so it is shown here as it is. Make a new service to send a resource
              somewhere else.
            </Text>
            <JsonView value={service.config} label={`Configuration of ${service.name}`} />
          </div>
        </ContentBlock.Content>
      </ContentBlock>
    </Screen>
  )
}

function EditService({ service }: { service: Service }) {
  const navigate = useNavigate()
  const save = useChange((input: TypedConfig) => servicesApi.update(service.id, input), {
    invalidate: [...invalidate, keys.services.one(service.id)],
    success: (input) => `${input.name} saved`,
  })
  const remove = useChange(() => servicesApi.remove(service.id), {
    invalidate,
    forget: [keys.services.one(service.id)],
    success: `${service.name} deleted`,
  })

  return (
    <Screen title={service.name} layout="column" trail={<Trail name={service.name} />}>
      <TypedConfigForm
        noun="Service"
        types={SERVICE_TYPES}
        initial={service}
        submitLabel="Save service"
        pending={save.isPending}
        error={save.error}
        onSubmit={(input) => save.mutate(input)}
        extraActions={
          <ConfirmAction
            trigger={<Button appearance="destructive">Delete</Button>}
            title={`Delete ${service.name}?`}
            description="Resources that use it must go back to Pangolin's service first. This cannot be undone."
            actionLabel="Delete service"
            onConfirm={async () => {
              await remove.mutateAsync(undefined)
              void navigate('/services', { replace: true })
            }}
          />
        }
      />
    </Screen>
  )
}
