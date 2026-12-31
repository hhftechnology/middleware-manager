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
import { width } from '@/lib/widths'

import { useChange } from '../../shared/useChange'

const TWO_YEARS = 730
/** The server refuses longer validity, shorter passwords and other names. */
const MAX_VALIDITY_DAYS = 1095
const MIN_PASSWORD_LENGTH = 12

// characters counts what the server counts: Unicode code points, so an emoji
// is one character, not the two UTF-16 units .length gives.
const characters = (value: string) => Array.from(value).length
const MAX_NAME_LENGTH = 64
const SAFE_NAME = /^[A-Za-z0-9._@-]+$/

/** Why the name would be refused, or nothing when it would be taken. */
function nameProblem(name: string): string | undefined {
  const trimmed = name.trim()
  if (trimmed === '') return undefined
  if (trimmed.length > MAX_NAME_LENGTH) return `Use at most ${MAX_NAME_LENGTH} characters.`
  if (!SAFE_NAME.test(trimmed) || trimmed === '.' || trimmed === '..')
    return 'Use only letters, digits, dots, hyphens, underscores and @.'
  return undefined
}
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
  const badName = nameProblem(draft.name)
  const shortPassword = draft.p12_password !== '' && characters(draft.p12_password) < MIN_PASSWORD_LENGTH
  const ready =
    draft.name.trim() !== '' &&
    badName === undefined &&
    characters(draft.p12_password) >= MIN_PASSWORD_LENGTH &&
    draft.validity_days >= 1 &&
    draft.validity_days <= MAX_VALIDITY_DAYS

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
        <Field
          name="client-name"
          label="Name"
          description="Who or what it is for, such as laptop or alice@example.com. Letters, digits, dots, hyphens, underscores and @."
          error={badName}
          invalid={badName !== undefined}
        >
          <Input className={width.name} value={draft.name} onValueChange={set('name')} maxLength={MAX_NAME_LENGTH} required />
        </Field>
        <Field name="client-validity" label="Valid for, in days" description="Up to 3 years (1095 days).">
          <NumberInput className={width.number}
            min={1}
            max={MAX_VALIDITY_DAYS}
            value={draft.validity_days}
            onValueChange={(v) => set('validity_days')(v ?? TWO_YEARS)}
          />
        </Field>
      </FieldRow>
      <Field
        name="client-password"
        label="File password"
        description="Protects the .p12 file you download, at least 12 characters. You type it once when you import the certificate."
        error={shortPassword ? `Use at least ${MIN_PASSWORD_LENGTH} characters.` : undefined}
        invalid={shortPassword}
      >
        <Input className={width.name}
          type="password"
          autoComplete="new-password"
          value={draft.p12_password}
          onValueChange={set('p12_password')}
          minLength={MIN_PASSWORD_LENGTH}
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
