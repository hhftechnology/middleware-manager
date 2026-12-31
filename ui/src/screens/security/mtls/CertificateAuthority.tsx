import { useState } from 'react'
import { BadgeCheck } from 'lucide-react'

import { keys } from '@/api/keys'
import { mtlsApi, type CAFileCleanupResult, type CARollover, type MTLSConfig, type NewCA } from '@/api/mtls'
import { ChangeError } from '@/components/ChangeError'
import { ConfirmAction } from '@/components/ConfirmAction'
import { DangerRow } from '@/components/DangerRow'
import { FactList, type Fact } from '@/components/FactList'
import { FieldRow } from '@/components/FieldRow'
import { Banner } from '@/design-system/components/Banner'
import { Button } from '@/design-system/components/Button'
import { ContentBlock } from '@/design-system/components/ContentBlock'
import { Field } from '@/design-system/components/Field'
import { Form } from '@/design-system/components/Form'
import { Input } from '@/design-system/components/Input'
import { NumberInput } from '@/design-system/components/NumberInput'
import { formatDate } from '@/lib/dates'
import { saveFile } from '@/lib/download'
import { width } from '@/lib/widths'

import { useChange } from '../../shared/useChange'
import { CertsPathForm } from './CertsPathForm'

const invalidate = [keys.mtls.all, keys.resources.all, keys.system.proxyStatus]
const FIVE_YEARS = 1825
/** The server refuses an authority valid for longer than ten years. */
const MAX_CA_DAYS = 3650
const EMPTY_CA: NewCA = { common_name: '', organization: '', country: '', validity_days: FIVE_YEARS }

function NewAuthority() {
  const [draft, setDraft] = useState<NewCA>(EMPTY_CA)
  const create = useChange((ca: NewCA) => mtlsApi.createCA(ca), {
    invalidate,
    success: 'Certificate authority created',
  })
  const set = <K extends keyof NewCA>(key: K) => (value: NewCA[K]) => setDraft((d) => ({ ...d, [key]: value }))
  return (
    <Form
      aria-label="New certificate authority"
      onSubmit={(event) => {
        event.preventDefault()
        create.mutate({ ...draft, common_name: draft.common_name.trim() })
      }}
    >
      <ChangeError error={create.error} />
      <Field name="ca-common-name" label="Name" description="Shown on every certificate it signs, such as Home Lab CA.">
        <Input className={width.name} value={draft.common_name} onValueChange={set('common_name')} required />
      </Field>
      <FieldRow>
        <Field name="ca-organization" label="Organization">
          <Input className={width.name} value={draft.organization} onValueChange={set('organization')} />
        </Field>
        <Field name="ca-country" label="Country code" description="Two letters, such as IN.">
          <Input className={width.digits} value={draft.country} onValueChange={set('country')} maxLength={2} />
        </Field>
      </FieldRow>
      <Field name="ca-validity" label="Valid for, in days">
        <NumberInput className={width.number} min={1} max={MAX_CA_DAYS} value={draft.validity_days} onValueChange={(v) => set('validity_days')(v ?? FIVE_YEARS)} />
      </Field>
      <Form.Actions>
        <Button type="submit" disabled={create.isPending || draft.common_name.trim() === ''}>
          Create certificate authority
        </Button>
      </Form.Actions>
    </Form>
  )
}

const PASSPHRASE_ENV = 'MTLS_CA_KEY_PASSPHRASE_FILE or MTLS_CA_KEY_PASSPHRASE'

/** What the reader needs to do about how the authority's private keys are kept, if anything. */
function KeyProtectionBanner({ protection }: { protection: string | null | undefined }) {
  switch (protection) {
    case 'unencrypted':
      return (
        <Banner type="warning" title="The private keys are stored unencrypted">
          Anyone who copies the database can sign certificates. Set {PASSPHRASE_ENV} on the Middleware Manager container
          and restart it, and the keys are encrypted on the next start.
        </Banner>
      )
    case 'locked':
      return (
        <Banner type="danger" title="The private keys are encrypted and no passphrase is set">
          Existing certificates keep working, but new ones cannot be signed. Set {PASSPHRASE_ENV} to the passphrase the
          keys were encrypted with, then restart Middleware Manager.
        </Banner>
      )
    case 'wrong_passphrase':
      return (
        <Banner type="danger" title="The passphrase does not open the private keys">
          Existing certificates keep working, but new ones cannot be signed. Check {PASSPHRASE_ENV}, then restart
          Middleware Manager.
        </Banner>
      )
    default:
      return null
  }
}

function keyProtectionLabel(protection: string | null | undefined) {
  switch (protection) {
    case 'encrypted':
      return 'Encrypted'
    case 'unencrypted':
      return 'Not encrypted'
    case 'locked':
      return 'Encrypted, no passphrase set'
    case 'wrong_passphrase':
      return 'Encrypted, wrong passphrase'
    default:
      return 'Unknown'
  }
}

const THIRTY_DAYS = 30
const EMPTY_ROLLOVER: CARollover = { ...EMPTY_CA, overlap_days: THIRTY_DAYS }

/** Replaces the authority while the old one stays trusted for a while, so devices can be moved over. */
function RolloverForm({ config }: { config: MTLSConfig }) {
  const [draft, setDraft] = useState<CARollover>(EMPTY_ROLLOVER)
  const rollover = useChange((ca: CARollover) => mtlsApi.rolloverCA(ca), {
    invalidate,
    success: 'New certificate authority created',
  })
  const set = <K extends keyof CARollover>(key: K) => (value: CARollover[K]) =>
    setDraft((d) => ({ ...d, [key]: value }))
  const busy = rollover.isPending || config.key_protection === 'locked' || config.key_protection === 'wrong_passphrase'
  return (
    <Form
      aria-label="Replace the certificate authority"
      onSubmit={(event) => {
        event.preventDefault()
        rollover.mutate({ ...draft, common_name: draft.common_name.trim() })
      }}
    >
      <ChangeError error={rollover.error} />
      <Field
        name="rollover-common-name"
        label="New name"
        description="New client certificates are signed by the new authority. The current one stays trusted until the overlap ends."
      >
        <Input className={width.name} value={draft.common_name} onValueChange={set('common_name')} required />
      </Field>
      <FieldRow>
        <Field name="rollover-validity" label="Valid for, in days">
          <NumberInput className={width.number}
            min={1}
            max={MAX_CA_DAYS}
            value={draft.validity_days}
            onValueChange={(v) => set('validity_days')(v ?? FIVE_YEARS)}
          />
        </Field>
        <Field name="rollover-overlap" label="Keep the current one trusted for, in days">
          <NumberInput className={width.number}
            min={1}
            max={365}
            value={draft.overlap_days}
            onValueChange={(v) => set('overlap_days')(v ?? THIRTY_DAYS)}
          />
        </Field>
      </FieldRow>
      <Form.Actions>
        <Button type="submit" appearance="secondary" disabled={busy || draft.common_name.trim() === ''}>
          Replace certificate authority
        </Button>
      </Form.Actions>
    </Form>
  )
}

/** The authority being replaced, trusted until its overlap ends. */
function PreviousAuthority({ config }: { config: MTLSConfig }) {
  // The confirmation names the authority shown here, so it cannot end the
  // overlap of a later rollover made meanwhile.
  const fingerprint = config.previous_ca_fingerprint ?? ''
  const end = useChange(() => mtlsApi.endCAOverlap(fingerprint), {
    invalidate,
    success: 'The previous certificate authority is no longer trusted',
  })
  return (
    <Banner type="info" title={`${config.previous_ca_subject ?? 'The previous authority'} is still trusted`}>
      <div className="flex flex-col gap-2">
        <span>
          Certificates it signed keep working until {formatDate(config.previous_ca_until)}. Issue new certificates to
          those devices before then.
        </span>
        <div>
          <ConfirmAction
            trigger={
              <Button appearance="secondary" size="small" disabled={!fingerprint}>
                Stop trusting it now
              </Button>
            }
            title="Stop trusting the previous certificate authority?"
            description="Every client certificate it signed stops working once Traefik loads the new configuration. This cannot be undone."
            actionLabel="Stop trusting it"
            onConfirm={() => end.mutateAsync(undefined)}
          />
        </div>
      </div>
    </Banner>
  )
}

function ExistingAuthority({ config, reportCleanup }: { config: MTLSConfig; reportCleanup: (result: CAFileCleanupResult) => void }) {
  const remove = useChange(async () => {
    const result = await mtlsApi.deleteCA()
    reportCleanup(result)
    return result
  }, {
    invalidate,
    success: (_args, result) => result.warning || 'Certificate authority deleted',
  })
  const crl = useChange(
    async () => {
      const file = await mtlsApi.downloadCRL()
      saveFile(file.blob, file.filename)
    },
    { invalidate: [], success: 'Revocation list downloaded' },
  )
  const facts: Fact[] = [
    { term: 'Subject', value: config.ca_subject, mono: true },
    { term: 'Expires', value: formatDate(config.ca_expiry) },
  ]
  if (config.layout === 'intermediate') {
    facts.push({ term: 'Signing intermediate expires', value: formatDate(config.issuer_expiry) })
  }
  if (config.key_protection) {
    facts.push({ term: 'Private keys', value: keyProtectionLabel(config.key_protection) })
  }
  if (typeof config.revoked_count === 'number') {
    facts.push({ term: 'Revoked certificates', value: String(config.revoked_count) })
  }
  return (
    <div className="flex flex-col gap-4">
      <KeyProtectionBanner protection={config.key_protection} />
      {/* Keyed on the replaced authority, so an open confirmation is closed,
          not quietly pointed at another one, when a refetch brings a new one. */}
      {config.previous_ca_until ? (
        <PreviousAuthority key={config.previous_ca_fingerprint ?? ''} config={config} />
      ) : null}
      <FactList columns={2} facts={facts} />
      <div>
        <Button appearance="ghost" size="small" disabled={crl.isPending} onClick={() => crl.mutate(undefined)}>
          Download revocation list
        </Button>
      </div>
      <ChangeError error={crl.error} />
      <CertsPathForm initial={config.certs_base_path} />
      {config.previous_ca_until ? null : <RolloverForm config={config} />}
      <DangerRow
        title="Delete the certificate authority"
        description="Deletion removes all client certificates. To switch authorities while keeping resources protected, use Replace certificate authority."
        action={
          <ConfirmAction
            trigger={<Button appearance="destructive">Delete certificate authority</Button>}
            title="Delete the certificate authority?"
            description="You cannot delete this authority while any resource has mutual TLS enabled, including disabled resources. Deletion permanently removes the authority and all client certificates."
            actionLabel="Delete certificate authority"
            onConfirm={() => remove.mutateAsync(undefined)}
          />
        }
      />
    </div>
  )
}

/**
 * Folders that still hold files of a deleted authority. Shown with or without
 * a current authority, because the folders matter most after a delete.
 */
function LeftoverFiles({ folders, cleanup }: { folders: string[]; cleanup: ReturnType<typeof useCleanupFiles> }) {
  return (
    <Banner type="warning" title="Files of a deleted certificate authority are left">
      <div className="flex flex-col gap-2">
        <span>These folders still hold its files:</span>
        <ul aria-label="Folders with leftover files" className="flex flex-col gap-1 font-mono">
          {folders.map((folder) => (
            <li key={folder}>{folder}</li>
          ))}
        </ul>
        <span>Only files that belong to the deleted authority are removed. The current one is never touched.</span>
        <div>
          <Button
            appearance="secondary"
            size="small"
            disabled={cleanup.isPending}
            onClick={() => cleanup.mutate(undefined)}
          >
            Remove leftover files
          </Button>
        </div>
        <ChangeError error={cleanup.error} />
      </div>
    </Banner>
  )
}

function useCleanupFiles(reportCleanup: (result: CAFileCleanupResult) => void) {
  return useChange(async () => {
    const result = await mtlsApi.cleanupCAFiles()
    reportCleanup(result)
    return result
  }, {
    invalidate,
    success: (_args, result) => result.warning || 'The leftover CA files were removed',
  })
}

/** The certificate authority that signs client certificates: made here, or shown with its details. */
export function CertificateAuthority({ config }: { config: MTLSConfig }) {
  const [manualFolders, setManualFolders] = useState<string[]>([])
  const [progressWarning, setProgressWarning] = useState<string>()
  const reportCleanup = (result: CAFileCleanupResult) => {
    const folders = result.manual_folders
    if (folders?.length) {
      setManualFolders((prior) => [...new Set([...prior, ...folders])])
    }
    setProgressWarning(result.cleanup_progress_warning)
  }
  const cleanup = useCleanupFiles(reportCleanup)
  return (
    <ContentBlock headingLevel={2}>
      <ContentBlock.Header icon={BadgeCheck}>Certificate authority</ContentBlock.Header>
      <ContentBlock.Content>
        {manualFolders.length > 0 && (
          <Banner
            className="mb-4"
            title="Remove CA files by hand"
            type="warning"
            dismissLabel="Dismiss manual cleanup warning"
            onDismiss={() => setManualFolders([])}
          >
            <p>Remove only files belonging to the deleted authority from the ca subfolder of:</p>
            <ul aria-label="Folders requiring manual cleanup" className="flex flex-col gap-1 font-mono">
              {manualFolders.map((folder) => <li key={folder}>{folder}</li>)}
            </ul>
          </Banner>
        )}
        {progressWarning && (
          <Banner className="mb-4" title="Cleanup progress not saved" type="warning">
            <p>{progressWarning}</p>
            {!config.ca_files_left?.length && (
              <Button appearance="secondary" size="small" disabled={cleanup.isPending} onClick={() => cleanup.mutate(undefined)}>
                Remove leftover files
              </Button>
            )}
            <ChangeError error={cleanup.error} />
          </Banner>
        )}
        {config.ca_files_left?.length ? (
          <div className="mb-4">
            <LeftoverFiles folders={config.ca_files_left} cleanup={cleanup} />
          </div>
        ) : null}
        {config.has_ca ? (
          <ExistingAuthority config={config} reportCleanup={reportCleanup} />
        ) : (
          <div className="flex flex-col gap-6">
            <CertsPathForm initial={config.certs_base_path} />
            <NewAuthority />
          </div>
        )}
      </ContentBlock.Content>
    </ContentBlock>
  )
}
