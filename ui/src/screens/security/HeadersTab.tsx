import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { FileLock } from 'lucide-react'

import { keys } from '@/api/keys'
import { securityApi, type SecureHeaders } from '@/api/security'
import { ChangeError } from '@/components/ChangeError'
import { QueryState } from '@/components/QueryState'
import { ToggleRow } from '@/components/ToggleRow'
import { Button } from '@/design-system/components/Button'
import { ContentBlock } from '@/design-system/components/ContentBlock'
import { Field } from '@/design-system/components/Field'
import { Form } from '@/design-system/components/Form'
import { Input } from '@/design-system/components/Input'
import { width } from '@/lib/widths'

import { useChange } from '../shared/useChange'

const HEADER_FIELDS: { key: keyof SecureHeaders; label: string; description: string }[] = [
  { key: 'hsts', label: 'Strict-Transport-Security', description: 'Tells browsers to use HTTPS only.' },
  {
    key: 'x_content_type_options',
    label: 'X-Content-Type-Options',
    description: 'Stops browsers guessing file types.',
  },
  { key: 'x_frame_options', label: 'X-Frame-Options', description: 'Controls whether other sites can frame yours.' },
  { key: 'x_xss_protection', label: 'X-XSS-Protection', description: 'For older browsers only.' },
  { key: 'referrer_policy', label: 'Referrer-Policy', description: 'How much of the address is sent on links.' },
  {
    key: 'csp',
    label: 'Content-Security-Policy',
    description: 'Which sources a page may load from. Leave empty to skip.',
  },
  { key: 'permissions_policy', label: 'Permissions-Policy', description: 'Which browser features pages may use.' },
]

const invalidate = [keys.security.config, keys.system.proxyStatus]

function HeadersForm({ initial }: { initial: SecureHeaders }) {
  const [headers, setHeaders] = useState(initial)
  const save = useChange((next: SecureHeaders) => securityApi.setSecureHeaders(next), {
    invalidate,
    success: 'Secure headers saved',
  })
  return (
    <Form
      aria-label="Secure header values"
      onSubmit={(event) => {
        event.preventDefault()
        save.mutate(headers)
      }}
    >
      <ChangeError error={save.error} />
      {HEADER_FIELDS.map((field) => (
        <Field key={field.key} name={field.key} label={field.label} description={field.description}>
          <Input
            className={`${width.full} font-mono`}
            value={headers[field.key]}
            onValueChange={(value) => setHeaders((current) => ({ ...current, [field.key]: value }))}
          />
        </Field>
      ))}
      <Form.Actions>
        <Button type="submit" disabled={save.isPending}>
          Save headers
        </Button>
      </Form.Actions>
    </Form>
  )
}

/** The response headers each resource can add with one switch on its Security tab. */
export function HeadersTab() {
  const config = useQuery({ queryKey: keys.security.config, queryFn: securityApi.config })
  const toggle = useChange((on: boolean) => securityApi.toggle('secure-headers', on), {
    invalidate,
    success: (on) => `Secure headers turned ${on ? 'on' : 'off'}`,
  })
  return (
    <div className="flex flex-col gap-4 pt-4">
      <QueryState query={config} label="the secure headers" rows={4}>
        {(data) => (
          <ContentBlock headingLevel={2}>
            <ContentBlock.Header icon={FileLock}>Secure headers</ContentBlock.Header>
            <ContentBlock.Content>
              <div className="flex flex-col gap-6">
                <ChangeError error={toggle.error} />
                <ToggleRow
                  label="Secure headers"
                  description="When this is off, no resource adds these headers, even one that has them turned on."
                  enabled={data.secure_headers_enabled}
                  pending={toggle.isPending}
                  onChange={(on) => toggle.mutate(on)}
                />
                <HeadersForm initial={data.secure_headers} />
              </div>
            </ContentBlock.Content>
          </ContentBlock>
        )}
      </QueryState>
    </div>
  )
}
