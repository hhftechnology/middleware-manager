import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'

import { keys } from '@/api/keys'
import { middlewarePath } from '@/app/routes'
import { middlewaresApi, type Middleware } from '@/api/middlewares'
import { resourcesApi } from '@/api/resources'
import { QueryState } from '@/components/QueryState'
import { AppLink, NewLink } from '@/components/RouterLinks'
import { Screen } from '@/components/Screen'
import { Input } from '@/design-system/components/Input'
import { Table, type TableColumn } from '@/design-system/components/Table'
import { middlewareTypeLabel } from '@/lib/middlewareTypes'
import { usageByMiddleware } from '@/lib/resources'
import { width } from '@/lib/widths'

import { ProxyWarnings } from '../shared/ProxyWarnings'

interface Row extends Middleware {
  usedBy: number
}

const COLUMNS: TableColumn<Row>[] = [
  {
    key: 'name',
    header: 'Name',
    rowTarget: true,
   
    renderCell: (row) => (
      <AppLink to={middlewarePath(row.id)}>
        {row.name}
      </AppLink>
    ),
  },
  {
    key: 'type',
    header: 'Type',
    sortValue: (row) => middlewareTypeLabel(row.type),
    renderCell: (row) => middlewareTypeLabel(row.type) },
  { key: 'usedBy', header: 'Used by', numeric: true },
]

/** Every middleware Middleware Manager keeps, with how many resources use each one. */
export function MiddlewaresScreen() {
  const [query, setQuery] = useState('')
  const middlewares = useQuery({ queryKey: keys.middlewares.all, queryFn: middlewaresApi.list })
  const resources = useQuery({ queryKey: keys.resources.list('all'), queryFn: () => resourcesApi.list('all') })
  const usage = usageByMiddleware(resources.data ?? [])
  const needle = query.trim().toLowerCase()

  return (
    <Screen
      title="Middlewares"
      actions={
        <NewLink to="/middlewares/new">New middleware</NewLink>
      }
    >
      <ProxyWarnings />
      <Input
        className={width.name}
        aria-label="Filter by name or type"
        placeholder="Filter by name or type"
        value={query}
        onValueChange={(next) => setQuery(next)}
      />
      <QueryState query={middlewares} label="middlewares">
        {(list) => {
          const rows = list
            .filter(
              (m) =>
                needle === '' ||
                m.name.toLowerCase().includes(needle) ||
                middlewareTypeLabel(m.type).toLowerCase().includes(needle),
            )
            .map((m) => ({ ...m, usedBy: usage.get(m.id)?.length ?? 0 }))
          return (
            <Table<Row>
              label="Middlewares"
              sortable
              idKey="id"
              columns={COLUMNS}
              data={rows}
              emptyState={
                needle ? 'No middleware matches that filter.' : 'No middlewares yet. Make one to get started.'
              }
            />
          )
        }}
      </QueryState>
    </Screen>
  )
}
