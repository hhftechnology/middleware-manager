import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'

import { keys } from '@/api/keys'
import { QueryState } from '@/components/QueryState'
import { Badge } from '@/design-system/components/Badge'
import { Input } from '@/design-system/components/Input'
import { Table, type TableColumn } from '@/design-system/components/Table'
import { liveStatus, matchesAny } from '@/lib/traefikStatus'
import { width } from '@/lib/widths'

/** Thirty seconds: the live view follows Traefik without asking it on every render. */
const LIVE_REFRESH_MS = 30_000

export function StatusBadge({ status }: { status: string | undefined }) {
  const state = liveStatus(status)
  return <Badge color={state.tone}>{state.label}</Badge>
}

export interface LiveListProps<T extends { name: string }> {
  /** Which part of Traefik's API this is, such as "routers". Also the cache key. */
  part: string
  /** The list's name, for the table and its loading and error states. */
  label: string
  fetch: () => Promise<T[]>
  columns: TableColumn<T>[]
  /** The field that tells two items apart; Traefik's names are unique within a list. */
  idKey: Extract<keyof T, string>
  /** The fields a filter looks in. */
  searchable: (item: T) => readonly (string | undefined | null)[]
}

/** One of Traefik's live lists, read from its API and refreshed while the page is open. */
export function LiveList<T extends { name: string }>(props: LiveListProps<T>) {
  const { part, label, fetch, columns, idKey, searchable } = props
  const [query, setQuery] = useState('')
  const live = useQuery({ queryKey: keys.traefik.part(part), queryFn: fetch, refetchInterval: LIVE_REFRESH_MS })
  return (
    <div className="flex flex-col gap-4 pt-4">
      <Input className={width.name} aria-label={`Filter ${label}`} placeholder={`Filter ${label}`} value={query} onValueChange={setQuery} />
      <QueryState query={live} label={label} rows={6}>
        {(items) => (
          <Table<T>
            label={label}
            sortable
            idKey={idKey}
            columns={columns}
            data={items.filter((item) => matchesAny(searchable(item), query))}
            emptyState={query.trim() ? `No ${label} match that filter.` : `Traefik reports no ${label}.`}
          />
        )}
      </QueryState>
    </div>
  )
}
