import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Ellipsis, Users } from 'lucide-react'

import { keys } from '@/api/keys'
import { ApiError } from '@/api/client'
import { mtlsApi, type MTLSClient, type RevocationStatus } from '@/api/mtls'
import { ConfirmAction } from '@/components/ConfirmAction'
import { QueryState } from '@/components/QueryState'
import { Badge } from '@/design-system/components/Badge'
import { Banner } from '@/design-system/components/Banner'
import { Button } from '@/design-system/components/Button'
import { ContentBlock } from '@/design-system/components/ContentBlock'
import { Menu } from '@/design-system/components/Menu'
import { Table, type TableColumn } from '@/design-system/components/Table'
import { formatDate, isPast } from '@/lib/dates'
import { saveFile } from '@/lib/download'

import { useChange } from '../../shared/useChange'
import { NewClientForm } from './NewClientForm'

const invalidate = [keys.mtls.all]

type Tone = 'green' | 'red' | 'neutral' | 'amber'

/** How a revoked certificate stands at Traefik's door, from what Traefik's API says. */
function revokedState(client: MTLSClient, revocation: RevocationStatus | undefined): { label: string; tone: Tone } {
  // With no answer from Middleware Manager, nothing says Traefik refuses it.
  switch (revocation?.state ?? 'unchecked') {
    case 'recorded':
      return { label: 'Revoked here only', tone: 'amber' }
    case 'unchecked':
      return { label: 'Revoked, not confirmed', tone: 'neutral' }
    case 'pending':
      if (revocation?.pending?.includes(client.id)) return { label: 'Revoked, waiting for Traefik', tone: 'amber' }
      return { label: 'Revoked', tone: 'red' }
    default:
      return { label: 'Revoked', tone: 'red' }
  }
}

function clientState(client: MTLSClient, revocation: RevocationStatus | undefined): { label: string; tone: Tone } {
  if (client.revoked) return revokedState(client, revocation)
  if (isPast(client.expiry)) return { label: 'Expired', tone: 'neutral' }
  if (client.ca_status === 'retired') return { label: 'Old authority', tone: 'neutral' }
  if (client.ca_status === 'previous') return { label: 'Replace soon', tone: 'amber' }
  return { label: 'Valid', tone: 'green' }
}

/** The banner over the list, for each state in which Traefik does not yet refuse every revoked certificate. */
const REVOCATION_TITLE: Partial<Record<RevocationStatus['state'], string>> = {
  pending: 'Traefik has not loaded every revocation yet',
  recorded: 'Traefik still accepts revoked certificates',
  unchecked: 'Traefik could not be asked about revocations',
}

/** While Traefik has not loaded a revocation, ask it again this often. */
const PENDING_REFRESH_MS = 5000

const REVOKE_ENFORCED =
  'Traefik refuses this certificate once it loads the new configuration, usually within a few seconds. It stops offering its download too. This cannot be undone.'
const REVOKE_NOT_ENFORCED =
  "Middleware Manager marks it revoked and stops offering its download. Traefik keeps accepting it until it loads HHF Technology's mtlswhitelist v0.5.0 or later, the only build that checks the revocation list. This cannot be undone."

const DELETE_NOT_ENFORCED =
  "The certificate is marked revoked and then removed from Middleware Manager. Traefik keeps accepting a copy still in use until it loads HHF Technology's mtlswhitelist v0.5.0 or later, the only build that checks the revocation list."

function ClientActions({ client, enforced }: { client: MTLSClient; enforced: boolean }) {
  const [asking, setAsking] = useState<'revoke' | 'delete' | null>(null)
  const revoke = useChange(() => mtlsApi.revokeClient(client.id), {
    invalidate,
    success: (_args, result) => {
      if (result?.state === 'recorded') {
        return `${client.name} marked revoked, but Traefik still accepts it`
      }
      if (result?.supported === false) {
        return `${client.name} revoked. Middleware Manager cannot confirm yet that every Traefik refuses it.`
      }
      return result?.state === 'pending' ? `${client.name} revoked. Waiting for Traefik to load it.` : `${client.name} revoked`
    },
  })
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
      <Menu>
        <Menu.Trigger
          render={
            <Button appearance="ghost" size="small" startIcon={Ellipsis} aria-label={`More actions for ${client.name}`} />
          }
        />
        <Menu.Popup>
          {client.revoked ? null : <Menu.Item onClick={() => setAsking('revoke')}>Revoke</Menu.Item>}
          <Menu.Item destructive onClick={() => setAsking('delete')}>
            Delete
          </Menu.Item>
        </Menu.Popup>
      </Menu>
      <ConfirmAction
        open={asking === 'revoke'}
        onOpenChange={(open) => setAsking(open ? 'revoke' : null)}
        title={`Revoke ${client.name}?`}
        description={enforced ? REVOKE_ENFORCED : REVOKE_NOT_ENFORCED}
        actionLabel="Revoke certificate"
        onConfirm={() => revoke.mutateAsync(undefined)}
      />
      <ConfirmAction
        open={asking === 'delete'}
        onOpenChange={(open) => setAsking(open ? 'delete' : null)}
        title={`Delete ${client.name}?`}
        description={
          client.revoked || isPast(client.expiry)
            ? 'The certificate and its download are removed from Middleware Manager.'
            : enforced
              ? 'The certificate is revoked and then removed from Middleware Manager, so it stops working even if a copy is still in use.'
              : DELETE_NOT_ENFORCED
        }
        actionLabel="Delete certificate"
        onConfirm={() => remove.mutateAsync(undefined)}
      />
    </div>
  )
}

const columns = (enforced: boolean, revocation: RevocationStatus | undefined): TableColumn<MTLSClient>[] => [
  { key: 'name', header: 'Name' },
  {
    key: 'state',
    header: 'State',
    sortValue: (client) => clientState(client, revocation).label,
    renderCell: (client) => {
      const state = clientState(client, revocation)
      return <Badge color={state.tone}>{state.label}</Badge>
    },
  },
  { key: 'expiry', header: 'Expires', renderCell: (client) => formatDate(client.expiry) },
  {
    key: 'actions',
    sortable: false,
    header: <span className="sr-only">Actions</span>,
    align: 'right',
    renderCell: (client) => <ClientActions client={client} enforced={enforced} />,
  },
]

/** The client certificates the authority has signed, and a form to sign another. */
export function ClientCertificates() {
  const clients = useQuery({ queryKey: keys.mtls.clients, queryFn: mtlsApi.clients })
  const plugin = useQuery({ queryKey: keys.mtls.plugin, queryFn: mtlsApi.pluginCheck })
  const enforced = plugin.data?.supports_revocation === true
  // Asked even when no listed certificate is revoked: a deleted one stays on
  // the revoked list, and Traefik may not have loaded it yet.
  const revocation = useQuery({
    queryKey: keys.mtls.revocation,
    queryFn: mtlsApi.revocation,
    refetchInterval: (query) => (query.state.data?.state === 'pending' ? PENDING_REFRESH_MS : false),
  })
  const status = revocation.data
  const warn = status ? status.state in REVOCATION_TITLE : false
  return (
    <ContentBlock headingLevel={2}>
      <ContentBlock.Header icon={Users}>Client certificates</ContentBlock.Header>
      <ContentBlock.Content>
        <div className="flex flex-col gap-6">
          {status && warn ? (
            <Banner
              type={status.state === 'pending' ? 'info' : 'warning'}
              title={REVOCATION_TITLE[status.state]}
            >
              {status.message}
            </Banner>
          ) : null}
          {revocation.error instanceof ApiError && revocation.error.status === 403 ? (
            <Banner type="info" title="Sign in to check the revocations">
              Set ADMIN_TOKEN on Middleware Manager and sign in to see whether Traefik refuses the revoked
              certificates.
            </Banner>
          ) : revocation.isError ? (
            <Banner
              type="warning"
              title="Middleware Manager could not check the revocations"
              action={
                <Button
                  appearance="secondary"
                  size="small"
                  disabled={revocation.isFetching}
                  onClick={() => void revocation.refetch()}
                >
                  Check again
                </Button>
              }
            >
              It is not known whether Traefik refuses the revoked certificates.
            </Banner>
          ) : null}
          <QueryState query={clients} label="client certificates">
            {(list) => (
              <Table<MTLSClient>
                label="Client certificates"
                sortable
                idKey="id"
                columns={columns(enforced, status)}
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
