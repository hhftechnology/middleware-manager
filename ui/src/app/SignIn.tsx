import { useState } from 'react'

import { authApi } from '@/api/auth'
import { errorMessage } from '@/components/QueryState'
import { Banner } from '@/design-system/components/Banner'
import { Button } from '@/design-system/components/Button'
import { Card } from '@/design-system/components/Card'
import { Field } from '@/design-system/components/Field'
import { Form } from '@/design-system/components/Form'
import { Input } from '@/design-system/components/Input'
import { Heading, Text } from '@/design-system/components/Text'
import { width } from '@/lib/widths'

/**
 * Asks for the admin token the operator set as ADMIN_TOKEN. The token is sent
 * once and traded for a session cookie the page cannot read.
 */
export function SignIn({ onSignedIn }: { onSignedIn: () => void | Promise<void> }) {
  const [token, setToken] = useState('')
  const [error, setError] = useState<unknown>(null)
  const [pending, setPending] = useState(false)

  return (
    <main className="flex min-h-screen items-center justify-center p-4">
      <Card padding={4} className="w-full max-w-md">
        <Heading level={1}>Sign in to Middleware Manager</Heading>
        <Text color="subtle">Enter the admin token set as ADMIN_TOKEN on this Middleware Manager.</Text>
        <Form
          aria-label="Sign in"
          onSubmit={(event) => {
            event.preventDefault()
            setPending(true)
            setError(null)
            authApi
              .login(token.trim())
              .then(() => {
                setToken('')
                return onSignedIn()
              })
              .catch((cause: unknown) => setError(cause))
              .finally(() => setPending(false))
          }}
        >
          {error ? (
            <Banner type="danger" title="You are not signed in">
              {errorMessage(error)}
            </Banner>
          ) : null}
          <Field name="admin-token" label="Admin token">
            <Input className={width.full} type="password" autoComplete="current-password" value={token} onValueChange={setToken} required />
          </Field>
          <Form.Actions>
            <Button type="submit" disabled={pending || token.trim() === ''}>
              Sign in
            </Button>
          </Form.Actions>
        </Form>
      </Card>
    </main>
  )
}
