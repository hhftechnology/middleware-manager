import { useState } from 'react'
import { BadgeCheck } from 'lucide-react'

import { keys } from '@/api/keys'
import { mtlsApi, type MTLSConfig, type NewCA } from '@/api/mtls'
import { ChangeError } from '@/components/ChangeError'
import { ConfirmAction } from '@/components/ConfirmAction'
import { Button } from '@/design-system/components/Button'
import { ContentBlock } from '@/design-system/components/ContentBlock'
import { Field } from '@/design-system/components/Field'
import { Form } from '@/design-system/components/Form'
import { Input } from '@/design-system/components/Input'
import { NumberInput } from '@/design-system/components/NumberInput'
import { Text } from '@/design-system/components/Text'
import { formatDate } from '@/lib/dates'

import { useChange } from '../../shared/useChange'
import { CertsPathForm } from './CertsPathForm'

const invalidate = [keys.mtls.all, keys.resources.all, keys.system.proxyStatus]
const FIVE_YEARS = 1825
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
        <Input value={draft.common_name} onValueChange={set('common_name')} required />
      </Field>
      <Form.Row>
        <Field name="ca-organization" label="Organization">
          <Input value={draft.organization} onValueChange={set('organization')} />
        </Field>
        <Field name="ca-country" label="Country code" description="Two letters, such as IN.">
          <Input value={draft.country} onValueChange={set('country')} maxLength={2} />
        </Field>
      </Form.Row>
      <Field name="ca-validity" label="Valid for, in days">
        <NumberInput min={1} value={draft.validity_days} onValueChange={(v) => set('validity_days')(v ?? FIVE_YEARS)} />
      </Field>
      <Form.Actions>
        <Button type="submit" disabled={create.isPending || draft.common_name.trim() === ''}>
          Create certificate authority
        </Button>
      </Form.Actions>
    </Form>
  )
}

function ExistingAuthority({ config }: { config: MTLSConfig }) {
  const remove = useChange(() => mtlsApi.deleteCA(), { invalidate, success: 'Certificate authority deleted' })
  return (
    <div className="flex flex-col gap-4">
      <dl className="grid grid-cols-1 gap-3 sm:grid-cols-2">
        <div className="flex flex-col gap-1">
          <Text render={<dt />} size="sm" color="subtle">
            Subject
          </Text>
          <Text render={<dd />} mono>
            {config.ca_subject}
          </Text>
        </div>
        <div className="flex flex-col gap-1">
          <Text render={<dt />} size="sm" color="subtle">
            Expires
          </Text>
          <Text render={<dd />}>{formatDate(config.ca_expiry)}</Text>
        </div>
      </dl>
      <CertsPathForm initial={config.certs_base_path} />
      <div>
        <ConfirmAction
          trigger={<Button appearance="destructive">Delete certificate authority</Button>}
          title="Delete the certificate authority?"
          description="Every client certificate it signed stops working, and resources with mutual TLS refuse all visitors until you make a new one. This cannot be undone."
          actionLabel="Delete certificate authority"
          onConfirm={() => remove.mutateAsync(undefined)}
        />
      </div>
    </div>
  )
}

/** The certificate authority that signs client certificates: made here, or shown with its details. */
export function CertificateAuthority({ config }: { config: MTLSConfig }) {
  return (
    <ContentBlock headingLevel={2}>
      <ContentBlock.Header icon={BadgeCheck}>Certificate authority</ContentBlock.Header>
      <ContentBlock.Content>
        {config.has_ca ? (
          <ExistingAuthority config={config} />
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
