import { useState } from 'react'

import { keys } from '@/api/keys'
import { mtlsApi, type NewClient } from '@/api/mtls'
import { ChangeError } from '@/components/ChangeError'
import { FieldRow } from '@/components/FieldRow'
import { Button } from '@/design-system/components/Button'
import { Checkbox } from '@/design-system/components/Checkbox'
import { Field } from '@/design-system/components/Field'
import { Form } from '@/design-system/components/Form'
import { Input } from '@/design-system/components/Input'
import { NumberInput } from '@/design-system/components/NumberInput'

import { useChange } from '../../shared/useChange'

const TWO_YEARS = 730
const EMPTY: NewClient = { name: '', validity_days: TWO_YEARS, p12_password: '', legacy_p12: false }

/**
 * Signs a client certificate. The password protects the downloadable .p12
 * file; it is sent once and never shown again, so the form clears after.
 */
export function NewClientForm() {
  const [draft, setDraft] = useState<NewClient>(EMPTY)
  const create = useChange((client: NewClient) => mtlsApi.createClient(client), {
    invalidate: [keys.mtls.all],
    success: (client) => `Certificate for ${client.name} created`,
  })
  const set =
    <K extends keyof NewClient>(key: K) =>
    (value: NewClient[K]) =>
      setDraft((d) => ({ ...d, [key]: value }))
  const ready = draft.name.trim() !== '' && draft.p12_password !== ''

  return (
    <Form
      aria-label="New client certificate"
      onSubmit={(event) => {
        event.preventDefault()
        create.mutate({ ...draft, name: draft.name.trim() }, { onSuccess: () => setDraft(EMPTY) })
      }}
    >
      <ChangeError error={create.error} />
      <FieldRow>
        <Field name="client-name" label="Name" description="Who or what it is for, such as Laptop.">
          <Input value={draft.name} onValueChange={set('name')} required />
        </Field>
        <Field name="client-validity" label="Valid for, in days">
          <NumberInput
            min={1}
            value={draft.validity_days}
            onValueChange={(v) => set('validity_days')(v ?? TWO_YEARS)}
          />
        </Field>
      </FieldRow>
      <Field
        name="client-password"
        label="File password"
        description="Protects the .p12 file you download. You type it once when you import the certificate."
      >
        <Input
          type="password"
          autoComplete="new-password"
          value={draft.p12_password}
          onValueChange={set('p12_password')}
          required
        />
      </Field>
      <Checkbox
        label="Older device format"
        description="For iOS and older systems that cannot open the modern .p12 format."
        checked={draft.legacy_p12}
        onCheckedChange={(checked) => set('legacy_p12')(checked === true)}
      />
      <Form.Actions>
        <Button type="submit" disabled={create.isPending || !ready}>
          Create certificate
        </Button>
      </Form.Actions>
    </Form>
  )
}
