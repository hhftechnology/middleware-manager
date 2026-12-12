import { useState } from 'react'
import { Route } from 'lucide-react'

import { keys } from '@/api/keys'
import { resourcesApi, type Resource } from '@/api/resources'
import { ChangeError } from '@/components/ChangeError'
import { Button } from '@/design-system/components/Button'
import { ContentBlock } from '@/design-system/components/ContentBlock'
import { Field } from '@/design-system/components/Field'
import { Form } from '@/design-system/components/Form'
import { NumberInput } from '@/design-system/components/NumberInput'
import { Text } from '@/design-system/components/Text'
import { splitList } from '@/lib/lists'

import { useChange } from '../shared/useChange'
import { HeadersBlock } from './HeadersBlock'

const invalidate = [keys.resources.all]

/**
 * How Traefik routes to the resource. Entry points and certificate names are
 * Pangolin's and shown as they are; the priority and the request headers are
 * what Middleware Manager can change on top.
 */
export function RouterTab({ resource }: { resource: Resource }) {
  const locked = resource.status !== 'active'
  return (
    <div className="flex flex-col gap-4 pt-4">
      <ContentBlock headingLevel={2}>
        <ContentBlock.Header icon={Route}>HTTP router</ContentBlock.Header>
        <ContentBlock.Content>
          <FromPangolin resource={resource} />
          <PriorityForm resource={resource} locked={locked} />
        </ContentBlock.Content>
      </ContentBlock>
      <HeadersBlock resource={resource} locked={locked} />
    </div>
  )
}

/** The router settings Pangolin owns, read only, so a person can see what Traefik is given. */
function FromPangolin({ resource }: { resource: Resource }) {
  const entrypoints = splitList(resource.entrypoints)
  const domains = splitList(resource.tls_domains)
  return (
    <dl className="grid grid-cols-1 gap-3 sm:grid-cols-2">
      <div className="flex flex-col gap-1">
        <Text render={<dt />} size="sm" color="subtle">
          Entry points, set by Pangolin
        </Text>
        <Text render={<dd />} mono>
          {entrypoints.length > 0 ? entrypoints.join(', ') : 'None'}
        </Text>
      </div>
      <div className="flex flex-col gap-1">
        <Text render={<dt />} size="sm" color="subtle">
          Extra certificate names, set by Pangolin
        </Text>
        <Text render={<dd />} mono>
          {domains.length > 0 ? domains.join(', ') : 'None'}
        </Text>
      </div>
    </dl>
  )
}

interface FormProps {
  resource: Resource
  locked: boolean
}

function PriorityForm({ resource, locked }: FormProps) {
  const [value, setValue] = useState<number | null>(resource.router_priority)
  const save = useChange((priority: number) => resourcesApi.setPriority(resource.id, priority), {
    invalidate,
    success: 'Router priority saved',
  })
  return (
    <Form
      aria-label="Router priority"
      onSubmit={(event) => {
        event.preventDefault()
        if (value !== null) save.mutate(value)
      }}
    >
      <ChangeError error={save.error} />
      <Field
        name="router-priority"
        label="Router priority"
        description="When two routers match a request, the higher number wins."
      >
        <NumberInput min={1} value={value} onValueChange={(next) => setValue(next)} disabled={locked} required />
      </Field>
      <Form.Actions>
        <Button type="submit" appearance="secondary" disabled={locked || save.isPending || value === null}>
          Save priority
        </Button>
      </Form.Actions>
    </Form>
  )
}
