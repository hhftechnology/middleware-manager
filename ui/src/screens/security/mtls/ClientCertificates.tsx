import { useQuery } from '@tanstack/react-query'
import { Users } from 'lucide-react'

import { keys } from '@/api/keys'
import { mtlsApi, type MTLSClient } from '@/api/mtls'
import { ConfirmAction } from '@/components/ConfirmAction'
import { QueryState } from '@/components/QueryState'
import { Badge } from '@/design-system/components/Badge'
import { Button } from '@/design-system/components/Button'
import { ContentBlock } from '@/design-system/components/ContentBlock'
import { Table, type TableColumn } from '@/design-system/components/Table'
import { formatDate, isPast } from '@/lib/dates'
import { saveFile } from '@/lib/download'

import { useChange } from '../../shared/useChange'
import { NewClientForm } from './NewClientForm'

const invalidate = [keys.mtls.all]

function clientState(client: MTLSClient): { label: string; tone: 'green' | 'red' | 'neutral' } {
  if (client.revoked) return { label: 'Revoked', tone: 'red' }
  if (isPast(client.expiry)) return { label: 'Expired', tone: 'neutral' }
  return { label: 'Valid', tone: 'green' }
}

function ClientActions({ client }: { client: MTLSClient }) {
  const revoke = useChange(() => mtlsApi.revokeClient(client.id), { invalidate, success: `${client.name} marked revoked` })
  const remove = useChange(() => mtlsApi.deleteClient(client.id), { invalidate, success: `${client.name} deleted` })
  const download = useChange(
    async () => {
      const file = await mtlsApi.downloadClient(client.id, client.name)
      saveFile(file.blob, file.filename)
    },
    { invalidate, success: `${client.name} downloaded` },
  )
  return (
    <div className="flex items-center justify-end gap-2">
      {!client.revoked && client.downloaded ? <Badge color="neutral">Downloaded</Badge> : null}
      {client.revoked || client.downloaded ? null : (
        <ConfirmAction
          trigger={
            <Button appearance="ghost" size="small" aria-label={`Download ${client.name}`}>
              Download
            </Button>
          }
          title={`Download ${client.name}?`}
          description="The bundle holds this certificate and its private key, and it can be downloaded only once. Middleware Manager forgets the key after this download, so keep the file and its password safe. If the file is lost, create a new client certificate."
          actionLabel="Download bundle"
          onConfirm={() => download.mutateAsync(undefined)}
        />
      )}
      {client.revoked ? null : (
        <ConfirmAction
          trigger={
            <Button appearance="ghost" size="small" aria-label={`Revoke ${client.name}`}>
              Revoke
            </Button>
          }
          title={`Revoke ${client.name}?`}
          description="Middleware Manager marks it revoked and stops offering its download if it has not been downloaded yet. Traefik has no revocation list, so it keeps accepting this certificate until you replace the certificate authority and issue new certificates to your other devices. This cannot be undone."
          actionLabel="Revoke certificate"
          onConfirm={() => revoke.mutateAsync(undefined)}
        />
      )}
      <ConfirmAction
        trigger={
          <Button appearance="ghost" size="small" aria-label={`Delete ${client.name}`}>
            Delete
          </Button>
        }
        title={`Delete ${client.name}?`}
        description="The certificate and its download are removed from Middleware Manager. Revoke it first if it may still be in use."
        actionLabel="Delete certificate"
        onConfirm={() => remove.mutateAsync(undefined)}
      />
    </div>
  )
}

const COLUMNS: TableColumn<MTLSClient>[] = [
  { key: 'name', header: 'Name' },
  {
    key: 'state',
    header: 'State',
    sortValue: (client) => clientState(client).label,
    renderCell: (client) => {
      const state = clientState(client)
      return <Badge color={state.tone}>{state.label}</Badge>
    },
  },
  { key: 'expiry', header: 'Expires', renderCell: (client) => formatDate(client.expiry) },
  {
    key: 'actions',
    sortable: false,
    header: <span className="sr-only">Actions</span>,
    align: 'right',
    renderCell: (client) => <ClientActions client={client} />,
  },
]

/** The client certificates the authority has signed, and a form to sign another. */
export function ClientCertificates() {
  const clients = useQuery({ queryKey: keys.mtls.clients, queryFn: mtlsApi.clients })
  return (
    <ContentBlock headingLevel={2}>
      <ContentBlock.Header icon={Users}>Client certificates</ContentBlock.Header>
      <ContentBlock.Content>
        <div className="flex flex-col gap-6">
          <QueryState query={clients} label="client certificates">
            {(list) => (
              <Table<MTLSClient>
                label="Client certificates"
                sortable
                idKey="id"
                columns={COLUMNS}
                data={list}
                emptyState="No client certificates yet. Make one for each person or device."
              />
            )}
          </QueryState>
          <NewClientForm />
        </div>
      </ContentBlock.Content>
    </ContentBlock>
  )
}
