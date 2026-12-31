import { useQuery } from '@tanstack/react-query'
import { useNavigate, useParams } from 'react-router'

import { keys } from '@/api/keys'
import { middlewaresApi, type Middleware } from '@/api/middlewares'
import { middlewarePath } from '@/app/routes'
import { ConfirmAction } from '@/components/ConfirmAction'
import { QueryState } from '@/components/QueryState'
import { Crumb } from '@/components/RouterLinks'
import { Screen } from '@/components/Screen'
import { TypedConfigForm } from '@/components/TypedConfigForm'
import { Breadcrumbs } from '@/design-system/components/Breadcrumbs'
import { Button } from '@/design-system/components/Button'
import { MIDDLEWARE_TYPES } from '@/lib/middlewareTypes'
import type { TypedConfig } from '@/lib/typedConfig'

import { ProxyWarnings } from '../shared/ProxyWarnings'
import { useChange } from '../shared/useChange'

const invalidate = [keys.middlewares.all, keys.resources.all, keys.system.proxyStatus]

function Trail({ name }: { name: string }) {
  return (
    <Breadcrumbs>
      <Crumb to="/middlewares">Middlewares</Crumb>
      <Crumb>{name}</Crumb>
    </Breadcrumbs>
  )
}

/** A new middleware at /middlewares/new, or an existing one at /middlewares/:id. */
export function MiddlewareEditScreen() {
  const { id } = useParams()
  return id === undefined ? <NewMiddleware /> : <ExistingMiddleware id={id} />
}

function NewMiddleware() {
  const navigate = useNavigate()
  const create = useChange((input: TypedConfig) => middlewaresApi.create(input), {
    invalidate,
    success: (input) => `${input.name} created`,
  })
  return (
    <Screen title="New middleware" layout="column" trail={<Trail name="New middleware" />}>
      <TypedConfigForm
        noun="New middleware"
        types={MIDDLEWARE_TYPES}
        initial={null}
        submitLabel="Create middleware"
        pending={create.isPending}
        error={create.error}
        onSubmit={(input) =>
          create.mutate(input, { onSuccess: (made) => void navigate(middlewarePath(made.id), { replace: true }) })
        }
      />
    </Screen>
  )
}

function ExistingMiddleware({ id }: { id: string }) {
  const middleware = useQuery({ queryKey: keys.middlewares.one(id), queryFn: () => middlewaresApi.get(id) })
  return (
    <QueryState query={middleware} label="the middleware" rows={4}>
      {(loaded) => <EditMiddleware key={loaded.id} middleware={loaded} />}
    </QueryState>
  )
}

function EditMiddleware({ middleware }: { middleware: Middleware }) {
  const navigate = useNavigate()
  const save = useChange((input: TypedConfig) => middlewaresApi.update(middleware.id, input), {
    invalidate: [...invalidate, keys.middlewares.one(middleware.id)],
    success: (input) => `${input.name} saved`,
  })
  const remove = useChange(() => middlewaresApi.remove(middleware.id), {
    invalidate,
    forget: [keys.middlewares.one(middleware.id)],
    success: `${middleware.name} deleted`,
  })

  return (
    <Screen title={middleware.name} layout="column" trail={<Trail name={middleware.name} />}>
      <ProxyWarnings middlewareId={middleware.id} />
      <TypedConfigForm
        noun="Middleware"
        types={MIDDLEWARE_TYPES}
        initial={middleware}
        submitLabel="Save middleware"
        pending={save.isPending}
        error={save.error}
        onSubmit={(input) => save.mutate(input)}
        extraActions={
          <ConfirmAction
            trigger={<Button appearance="destructive">Delete</Button>}
            title={`Delete ${middleware.name}?`}
            description="Resources that use it must let go of it first. This cannot be undone."
            actionLabel="Delete middleware"
            onConfirm={async () => {
              await remove.mutateAsync(undefined)
              void navigate('/middlewares', { replace: true })
            }}
          />
        }
      />
    </Screen>
  )
}
