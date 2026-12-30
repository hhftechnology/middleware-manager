import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'

import { keys } from '@/api/keys'
import { servicePath } from '@/app/routes'
import { servicesApi, type Service } from '@/api/services'
import { QueryState } from '@/components/QueryState'
import { AppLink, NewLink } from '@/components/RouterLinks'
import { Screen } from '@/components/Screen'
import { Input } from '@/design-system/components/Input'
import { Table, type TableColumn } from '@/design-system/components/Table'
import { serviceSource } from '@/lib/services'
import { serviceTypeLabel } from '@/lib/serviceTypes'
import { width } from '@/lib/widths'

const COLUMNS: TableColumn<Service>[] = [
  {
    key: 'name',
    header: 'Name',
    rowTarget: true,
   
    renderCell: (service) => (
      <AppLink to={servicePath(service.id)}>
        {service.name}
      </AppLink>
    ),
  },
  {
    key: 'type',
    header: 'Type',
    sortValue: (service) => serviceTypeLabel(service.type),
    renderCell: (service) => serviceTypeLabel(service.type),
  },
  { key: 'source_type', header: 'Source', sortValue: serviceSource, renderCell: serviceSource },
]

/** The services a resource can send its traffic to instead of the one Pangolin gave it. */
export function ServicesScreen() {
  const [query, setQuery] = useState('')
  const services = useQuery({ queryKey: keys.services.all, queryFn: servicesApi.list })
  const needle = query.trim().toLowerCase()

  return (
    <Screen
      title="Services"
      actions={
        <NewLink to="/services/new">New service</NewLink>
      }
    >
      <Input
        className={width.name}
        aria-label="Filter by name or type"
        placeholder="Filter by name or type"
        value={query}
        onValueChange={(next) => setQuery(next)}
      />
      <QueryState query={services} label="services">
        {(list) => (
          <Table<Service>
            label="Services"
            sortable
            idKey="id"
            columns={COLUMNS}
            data={list.filter(
              (s) =>
                needle === '' ||
                s.name.toLowerCase().includes(needle) ||
                serviceTypeLabel(s.type).toLowerCase().includes(needle),
            )}
            emptyState={
              needle ? 'No service matches that filter.' : 'No services yet. Make one to send traffic your own way.'
            }
          />
        )}
      </QueryState>
    </Screen>
  )
}
