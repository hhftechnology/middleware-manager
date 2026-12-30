import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Layers } from 'lucide-react'

import { keys } from '@/api/keys'
import { middlewaresApi } from '@/api/middlewares'
import { resourcesApi, type Resource } from '@/api/resources'
import { middlewarePath } from '@/app/routes'
import { ChangeError } from '@/components/ChangeError'
import { AppLink } from '@/components/RouterLinks'
import { InlineFields } from '@/components/InlineFields'
import { Button } from '@/design-system/components/Button'
import { ContentBlock } from '@/design-system/components/ContentBlock'
import { Field } from '@/design-system/components/Field'
import { Form } from '@/design-system/components/Form'
import { NumberInput } from '@/design-system/components/NumberInput'
import { Select } from '@/design-system/components/Select'
import { Table, type TableColumn } from '@/design-system/components/Table'
import { parseAttached, type AttachedMiddleware } from '@/lib/chain'
import { width } from '@/lib/widths'

import { useChange } from '../shared/useChange'

export const DEFAULT_PRIORITY = 100

/** The middlewares this service keeps for a resource, highest priority first, with a way to add one. */
export function AttachedMiddlewares({ resource }: { resource: Resource }) {
  const attached = parseAttached(resource.middlewares)
  const invalidate = [keys.resources.all, keys.system.proxyStatus]
  const remove = useChange(
    (middleware: AttachedMiddleware) => resourcesApi.removeMiddleware(resource.id, middleware.id),
    {
      invalidate,
      success: (middleware) => `Removed ${middleware.name}`,
    },
  )

  const columns: TableColumn<AttachedMiddleware>[] = [
    {
      key: 'name',
      header: 'Middleware',
      renderCell: (middleware) => (
        <AppLink to={middlewarePath(middleware.id)}>
          {middleware.name}
        </AppLink>
      ),
    },
    { key: 'priority', header: 'Priority', numeric: true },
    {
      key: 'actions',
      header: <span className="sr-only">Actions</span>,
      align: 'right',
      renderCell: (middleware) => (
        <Button
          appearance="ghost"
          size="small"
          disabled={remove.isPending}
          aria-label={`Remove ${middleware.name}`}
          onClick={() => remove.mutate(middleware)}
        >
          Remove
        </Button>
      ),
    },
  ]

  return (
    <ContentBlock headingLevel={2}>
      <ContentBlock.Header icon={Layers}>Middlewares from Middleware Manager</ContentBlock.Header>
      <ContentBlock.Content>
        <ChangeError error={remove.error} />
        <Table<AttachedMiddleware>
          label="Middlewares on this resource"
          idKey="id"
          columns={columns}
          data={attached}
          emptyState="No middleware runs in front of this resource yet."
        />
        {resource.status === 'active' ? (
          <AddMiddleware resource={resource} attachedIds={attached.map((middleware) => middleware.id)} />
        ) : null}
      </ContentBlock.Content>
    </ContentBlock>
  )
}

function AddMiddleware({ resource, attachedIds }: { resource: Resource; attachedIds: string[] }) {
  const middlewares = useQuery({ queryKey: keys.middlewares.all, queryFn: middlewaresApi.list })
  const [choice, setChoice] = useState<string | null>(null)
  const [missing, setMissing] = useState(false)
  const [priority, setPriority] = useState<number | null>(DEFAULT_PRIORITY)
  const add = useChange(
    (args: { id: string; name: string; priority: number }) =>
      resourcesApi.assignMiddleware(resource.id, args.id, args.priority),
    { invalidate: [keys.resources.all, keys.system.proxyStatus], success: (args) => `Added ${args.name}` },
  )

  const available = (middlewares.data ?? []).filter((middleware) => !attachedIds.includes(middleware.id))
  if (middlewares.isSuccess && available.length === 0) return null

  const submit = () => {
    const picked = available.find((middleware) => middleware.id === choice)
    if (!picked) {
      setMissing(true)
      return
    }
    add.mutate(
      { id: picked.id, name: picked.name, priority: priority ?? DEFAULT_PRIORITY },
      { onSuccess: () => setChoice(null) },
    )
  }

  return (
    <Form
      aria-label="Add a middleware"
      onSubmit={(event) => {
        event.preventDefault()
        submit()
      }}
    >
      <ChangeError error={add.error} />
      <InlineFields
        action={
          <Button type="submit" appearance="secondary" disabled={add.isPending}>
            Add middleware
          </Button>
        }
      >
        <Field
          name="middleware"
          label="Middleware"
          nativeLabel={false}
          error={missing ? 'Choose a middleware to add.' : undefined}
        >
          <Select
            className={width.name}
            placeholder="Choose a middleware"
            value={choice}
            onValueChange={(value) => {
              setChoice(typeof value === 'string' ? value : null)
              setMissing(false)
            }}
          >
            {available.map((middleware) => (
              <Select.Item key={middleware.id} value={middleware.id}>
                {middleware.name}
              </Select.Item>
            ))}
          </Select>
        </Field>
        <Field name="priority" label="Priority" description="Higher runs first.">
          <NumberInput
            className={width.number}
            min={1}
            max={1000}
            value={priority}
            onValueChange={(value) => setPriority(value)}
          />
        </Field>
      </InlineFields>
    </Form>
  )
}
