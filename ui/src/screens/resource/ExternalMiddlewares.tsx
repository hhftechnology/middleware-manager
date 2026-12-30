import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Plug } from 'lucide-react'

import { keys } from '@/api/keys'
import { resourcesApi, type ExternalMiddleware, type Resource } from '@/api/resources'
import { traefikApi } from '@/api/traefik'
import { ChangeError } from '@/components/ChangeError'
import { InlineFields } from '@/components/InlineFields'
import { QueryState } from '@/components/QueryState'
import { Button } from '@/design-system/components/Button'
import { ContentBlock } from '@/design-system/components/ContentBlock'
import { Field } from '@/design-system/components/Field'
import { Form } from '@/design-system/components/Form'
import { NumberInput } from '@/design-system/components/NumberInput'
import { Select } from '@/design-system/components/Select'
import { Table, type TableColumn } from '@/design-system/components/Table'
import { Text } from '@/design-system/components/Text'
import { providerOf } from '@/lib/traefikNames'
import { width } from '@/lib/widths'

import { useChange } from '../shared/useChange'
import { DEFAULT_PRIORITY } from './AttachedMiddlewares'

/**
 * Middlewares another Traefik provider defines, such as a CrowdSec bouncer
 * in a file, added to this resource by their full Traefik name.
 */
export function ExternalMiddlewares({ resource }: { resource: Resource }) {
  const external = useQuery({
    queryKey: keys.resources.external(resource.id),
    queryFn: () => resourcesApi.externalMiddlewares(resource.id),
  })
  const remove = useChange((name: string) => resourcesApi.removeExternal(resource.id, name), {
    invalidate: [keys.resources.external(resource.id), keys.system.proxyStatus],
    success: (name) => `Removed ${name}`,
  })

  const columns: TableColumn<ExternalMiddleware>[] = [
    { key: 'middleware_name', header: 'Traefik name', renderCell: (row) => <Text mono>{row.middleware_name}</Text> },
    { key: 'priority', header: 'Priority', numeric: true },
    {
      key: 'actions',
      header: <span className="sr-only">Actions</span>,
      align: 'right',
      renderCell: (row) => (
        <Button
          appearance="ghost"
          size="small"
          disabled={remove.isPending}
          aria-label={`Remove ${row.middleware_name}`}
          onClick={() => remove.mutate(row.middleware_name)}
        >
          Remove
        </Button>
      ),
    },
  ]

  return (
    <ContentBlock headingLevel={2}>
      <ContentBlock.Header icon={Plug}>Middlewares from other providers</ContentBlock.Header>
      <ContentBlock.Content>
        <ChangeError error={remove.error} />
        <QueryState query={external} label="middlewares from other providers" rows={2}>
          {(rows) => (
            <>
              <Table<ExternalMiddleware>
                label="Middlewares from other providers on this resource"
                idKey="middleware_name"
                columns={columns}
                data={rows}
                emptyState="None. Add one Traefik already knows from a file, Docker labels or another provider."
              />
              {resource.status === 'active' ? (
                <AddExternal resource={resource} taken={rows.map((row) => row.middleware_name)} />
              ) : null}
            </>
          )}
        </QueryState>
      </ContentBlock.Content>
    </ContentBlock>
  )
}

function AddExternal({ resource, taken }: { resource: Resource; taken: string[] }) {
  const live = useQuery({ queryKey: keys.traefik.part('middlewares'), queryFn: traefikApi.middlewares })
  const [choice, setChoice] = useState<string | null>(null)
  const [missing, setMissing] = useState(false)
  const [priority, setPriority] = useState<number | null>(DEFAULT_PRIORITY)
  const add = useChange(
    (args: { name: string; priority: number }) =>
      resourcesApi.assignExternal(resource.id, args.name, args.priority, providerOf(args.name)),
    { invalidate: [keys.resources.external(resource.id), keys.system.proxyStatus], success: (args) => `Added ${args.name}` },
  )

  return (
    <QueryState query={live} label="the middlewares Traefik has loaded" rows={1}>
      {(middlewares) => {
        const names = middlewares
          .filter((middleware) => middleware.provider !== 'internal' && !taken.includes(middleware.name))
          .map((middleware) => middleware.name)
          .toSorted((a, b) => a.localeCompare(b))
        if (names.length === 0) {
          return (
            <Text size="sm" color="subtle">
              Traefik has no other middleware loaded that could be added here.
            </Text>
          )
        }
        return (
          <Form
            aria-label="Add a middleware from another provider"
            onSubmit={(event) => {
              event.preventDefault()
              if (!choice) {
                setMissing(true)
                return
              }
              const next = { name: choice, priority: priority ?? DEFAULT_PRIORITY }
              add.mutate(next, { onSuccess: () => setChoice(null) })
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
                name="external"
                label="Traefik middleware"
                description="Only ones Traefik has loaded are listed."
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
                  {names.map((name) => (
                    <Select.Item key={name} value={name}>
                      {name}
                    </Select.Item>
                  ))}
                </Select>
              </Field>
              <Field name="external-priority" label="Priority" description="Higher runs first.">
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
      }}
    </QueryState>
  )
}
