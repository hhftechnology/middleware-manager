import { useState } from 'react'
import { useMutation } from '@tanstack/react-query'
import { Database } from 'lucide-react'

import { datasourceApi, type DataSource, type DataSourceInput } from '@/api/datasource'
import { keys } from '@/api/keys'
import { ChangeError } from '@/components/ChangeError'
import { FieldRow } from '@/components/FieldRow'
import { Badge } from '@/design-system/components/Badge'
import { Banner } from '@/design-system/components/Banner'
import { Button } from '@/design-system/components/Button'
import { ContentBlock } from '@/design-system/components/ContentBlock'
import { Field } from '@/design-system/components/Field'
import { Form } from '@/design-system/components/Form'
import { Input } from '@/design-system/components/Input'
import { inputFrom, sourceLabel } from '@/lib/datasource'

import { useChange } from '../shared/useChange'

const invalidate = [keys.datasource.all, keys.resources.all, keys.traefik.all, keys.system.proxyStatus]

/** The test reads the success flag, so a failed connection is shown as an answer, not as an error. */
function ConnectionTest({ name }: { name: string }) {
  const test = useMutation({ mutationFn: () => datasourceApi.test(name) })
  return (
    <div className="flex flex-col gap-3">
      <div>
        <Button type="button" appearance="secondary" disabled={test.isPending} onClick={() => test.mutate()}>
          Test the saved connection
        </Button>
      </div>
      {test.data?.success === true ? (
        <Banner type="success" title="Connected">
          {test.data.message}
        </Banner>
      ) : null}
      {test.data?.success === false ? (
        <Banner type="danger" title="Could not connect">
          {test.data.error}
        </Banner>
      ) : null}
      <ChangeError error={test.error} />
    </div>
  )
}

/** One place Middleware Manager can read routers from, with its address and sign-in. */
export function DataSourceBlock({ name, source, active }: { name: string; source: DataSource; active: boolean }) {
  const [draft, setDraft] = useState<DataSourceInput>(() => inputFrom(source))
  const save = useChange((input: DataSourceInput) => datasourceApi.save(name, input), {
    invalidate,
    success: `${sourceLabel(name)} settings saved`,
  })
  const use = useChange(() => datasourceApi.setActive(name), {
    invalidate,
    success: `Now reading from ${sourceLabel(name)}`,
  })
  const label = sourceLabel(name)

  return (
    <ContentBlock headingLevel={2}>
      <ContentBlock.Header
        icon={Database}
        actions={
          active ? (
            <Badge color="green">In use</Badge>
          ) : (
            <Button appearance="secondary" size="small" disabled={use.isPending} onClick={() => use.mutate(undefined)}>
              Use {label}
            </Button>
          )
        }
      >
        {label}
      </ContentBlock.Header>
      <ContentBlock.Content>
        <div className="flex flex-col gap-6">
          <ChangeError error={use.error} />
          <Form
            aria-label={`${label} connection`}
            onSubmit={(event) => {
              event.preventDefault()
              save.mutate({ ...draft, url: draft.url.trim() })
            }}
          >
            <ChangeError error={save.error} />
            <Field name={`${name}-url`} label="Address" description="The API address, as this server reaches it.">
              <Input
                className="font-mono"
                type="url"
                value={draft.url}
                onValueChange={(url) => setDraft((d) => ({ ...d, url }))}
                required
              />
            </Field>
            <FieldRow>
              <Field name={`${name}-username`} label="User name" description="Only if the API asks for basic auth.">
                <Input
                  autoComplete="off"
                  value={draft.basic_auth.username}
                  onValueChange={(username) => setDraft((d) => ({ ...d, basic_auth: { ...d.basic_auth, username } }))}
                />
              </Field>
              <Field
                name={`${name}-password`}
                label="Password"
                description={source.basic_auth.password_set ? 'Saved. Leave empty to keep it.' : 'Not set.'}
              >
                <Input
                  type="password"
                  autoComplete="new-password"
                  value={draft.basic_auth.password}
                  onValueChange={(password) => setDraft((d) => ({ ...d, basic_auth: { ...d.basic_auth, password } }))}
                />
              </Field>
            </FieldRow>
            <Field
              name={`${name}-token`}
              label="Bearer token"
              description={source.bearer_token_set ? 'Saved. Leave empty to keep it.' : 'Only if the API asks for one.'}
            >
              <Input
                type="password"
                autoComplete="new-password"
                value={draft.bearer_token}
                onValueChange={(bearer_token) => setDraft((d) => ({ ...d, bearer_token }))}
              />
            </Field>
            <Form.Actions>
              <Button type="submit" disabled={save.isPending || draft.url.trim() === ''}>
                Save {label} settings
              </Button>
            </Form.Actions>
          </Form>
          <ConnectionTest name={name} />
        </div>
      </ContentBlock.Content>
    </ContentBlock>
  )
}
