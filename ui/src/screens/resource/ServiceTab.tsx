import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Server } from 'lucide-react'

import { keys } from '@/api/keys'
import { servicePath } from '@/app/routes'
import type { Resource } from '@/api/resources'
import { servicesApi } from '@/api/services'
import { ChangeError } from '@/components/ChangeError'
import { InlineFields } from '@/components/InlineFields'
import { QueryState } from '@/components/QueryState'
import { AppLink } from '@/components/RouterLinks'
import { Button } from '@/design-system/components/Button'
import { ContentBlock } from '@/design-system/components/ContentBlock'
import { Field } from '@/design-system/components/Field'
import { Form } from '@/design-system/components/Form'
import { Select } from '@/design-system/components/Select'
import { Text } from '@/design-system/components/Text'
import { serviceTypeLabel } from '@/lib/serviceTypes'
import { width } from '@/lib/widths'

import { useChange } from '../shared/useChange'

/** Where the resource sends traffic: Pangolin's own service, or one made here. */
export function ServiceTab({ resource }: { resource: Resource }) {
  const current = useQuery({
    queryKey: keys.resources.service(resource.id),
    queryFn: () => servicesApi.forResource(resource.id),
  })
  const invalidate = [keys.resources.service(resource.id), keys.resources.all]
  const unassign = useChange(() => servicesApi.unassign(resource.id), {
    invalidate,
    success: "Back to Pangolin's service",
  })

  return (
    <div className="flex flex-col gap-4 pt-4">
      <ContentBlock headingLevel={2}>
        <ContentBlock.Header icon={Server}>Service</ContentBlock.Header>
        <ContentBlock.Content>
          <QueryState query={current} label="the service" rows={2}>
            {(assigned) => (
              <>
                <ChangeError error={unassign.error} />
                {assigned ? (
                  <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
                    <div className="flex flex-col gap-1">
                      <Text weight="semibold">{assigned.service.name}</Text>
                      <Text size="sm" color="subtle">
                        {serviceTypeLabel(assigned.service.type)} made in Middleware Manager.{' '}
                        <AppLink to={servicePath(assigned.service.id)}>Edit it</AppLink>
                      </Text>
                    </div>
                    <Button
                      appearance="secondary"
                      disabled={unassign.isPending}
                      onClick={() => unassign.mutate(undefined)}
                    >
                      Use Pangolin's service
                    </Button>
                  </div>
                ) : (
                  <div className="flex flex-col gap-1">
                    <Text weight="semibold">Pangolin's service</Text>
                    <Text size="sm" color="subtle" mono>
                      {resource.service_id}
                    </Text>
                  </div>
                )}
                {resource.status === 'active' ? (
                  <ChooseService resourceId={resource.id} currentId={assigned?.service.id ?? null} />
                ) : null}
              </>
            )}
          </QueryState>
        </ContentBlock.Content>
      </ContentBlock>
    </div>
  )
}

function ChooseService({ resourceId, currentId }: { resourceId: string; currentId: string | null }) {
  const services = useQuery({ queryKey: keys.services.all, queryFn: servicesApi.list })
  const [choice, setChoice] = useState<string | null>(null)
  const [missing, setMissing] = useState(false)
  const assign = useChange((args: { id: string; name: string }) => servicesApi.assign(resourceId, args.id), {
    invalidate: [keys.resources.service(resourceId), keys.resources.all],
    success: (args) => `Traffic now goes to ${args.name}`,
  })

  const options = (services.data ?? []).filter((service) => service.id !== currentId)
  if (services.isSuccess && options.length === 0) {
    return (
      <Text size="sm" color="subtle">
        To send this resource somewhere else, <AppLink to="/services/new">create a service</AppLink> first.
      </Text>
    )
  }

  return (
    <Form
      aria-label="Use another service"
      onSubmit={(event) => {
        event.preventDefault()
        const picked = options.find((service) => service.id === choice)
        if (!picked) {
          setMissing(true)
          return
        }
        assign.mutate({ id: picked.id, name: picked.name }, { onSuccess: () => setChoice(null) })
      }}
    >
      <ChangeError error={assign.error} />
      <InlineFields
        action={
          <Button type="submit" appearance="secondary" disabled={assign.isPending}>
            Use this service
          </Button>
        }
      >
        <Field
          name="service"
          label="Use another service"
          nativeLabel={false}
          error={missing ? 'Choose a service to use.' : undefined}
        >
          <Select
            className={width.name}
            placeholder="Choose a service"
            value={choice}
            onValueChange={(value) => {
              setChoice(typeof value === 'string' ? value : null)
              setMissing(false)
            }}
          >
            {options.map((service) => (
              <Select.Item key={service.id} value={service.id}>
                {service.name}
              </Select.Item>
            ))}
          </Select>
        </Field>
      </InlineFields>
    </Form>
  )
}
