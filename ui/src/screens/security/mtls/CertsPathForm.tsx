import { useState } from 'react'

import { keys } from '@/api/keys'
import { mtlsApi } from '@/api/mtls'
import { ChangeError } from '@/components/ChangeError'
import { Button } from '@/design-system/components/Button'
import { Field } from '@/design-system/components/Field'
import { Form } from '@/design-system/components/Form'
import { Input } from '@/design-system/components/Input'
import { width } from '@/lib/widths'

import { useChange } from '../../shared/useChange'

/** The folder Middleware Manager writes the certificate authority's file to, shared with Traefik. */
export function CertsPathForm({ initial }: { initial: string }) {
  const [path, setPath] = useState(initial)
  const save = useChange((next: string) => mtlsApi.setCertsPath(next), {
    invalidate: [keys.mtls.all, keys.system.proxyStatus],
    success: 'Certificate folder saved',
  })
  return (
    <Form
      aria-label="Certificate folder"
      onSubmit={(event) => {
        event.preventDefault()
        save.mutate(path.trim())
      }}
    >
      <ChangeError error={save.error} />
      <Field
        name="certs-path"
        label="Certificate folder"
        description="Where Middleware Manager writes ca.crt for Traefik to read. Mount the same folder into both containers."
      >
        <Input className={`${width.full} font-mono`} value={path} onValueChange={(next) => setPath(next)} required />
      </Field>
      <Form.Actions>
        <Button type="submit" appearance="secondary" disabled={save.isPending || path.trim() === ''}>
          Save folder
        </Button>
      </Form.Actions>
    </Form>
  )
}
