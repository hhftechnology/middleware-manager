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
import { Checkbox } from '@/design-system/components/Checkbox'
import { ContentBlock } from '@/design-system/components/ContentBlock'
import { Field } from '@/design-system/components/Field'
import { Form } from '@/design-system/components/Form'
import { Input } from '@/design-system/components/Input'
import { Text } from '@/design-system/components/Text'
import { inputFrom, sourceLabel } from '@/lib/datasource'
import { width } from '@/lib/widths'

import { useChange } from '../shared/useChange'

const invalidate = [keys.datasource.all, keys.resources.all, keys.traefik.all, keys.system.proxyStatus]

/** The test reads the success flag, so a failed connection is shown as an answer, not as an error. */
function ConnectionResult({ test }: { test: ReturnType<typeof useConnectionTest> }) {
  return (
    <>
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
    </>
  )
}

function useConnectionTest(name: string) {
  return useMutation({ mutationFn: () => datasourceApi.test(name) })
}

/**
 * Pangolin's configuration is behind a credential, but this service serves it
 * to Traefik without one: anyone who reaches the port can read it.
 */
function OpenProviderWarning() {
  return (
    <Banner type="warning" title="Traefik reads Pangolin's configuration from here without a token">
      Pangolin asks for a credential, but anyone who reaches port 3456 can read the configuration it protects. Set
      PROVIDER_TOKEN on Middleware Manager and send the same token from Traefik's HTTP provider, or keep the port
      private.
    </Banner>
  )
}

/** One place Middleware Manager can read routers from, with its address and sign-in. */
export function DataSourceBlock({
  name,
  source,
  active,
  providerTokenSet,
}: {
  name: string
  source: DataSource
  active: boolean
  providerTokenSet: boolean
}) {
  const openProvider =
    name === 'pangolin' && !providerTokenSet && (source.basic_auth.password_set || source.bearer_token_set)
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
  const test = useConnectionTest(name)
  // The source in use is open; another stays one line until asked for.
  const [editing, setEditing] = useState(active)
  const open = active || editing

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
        <div className="flex flex-col gap-4">
          {openProvider ? <OpenProviderWarning /> : null}
          <ChangeError error={use.error} />
          {open ? null : (
            <div className="flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
              <Text size="sm" color="subtle" mono className="truncate">
                {source.url.trim() === '' ? 'No address set.' : source.url}
              </Text>
              <Button appearance="ghost" size="small" onClick={() => setEditing(true)}>
                Edit {label} settings
              </Button>
            </div>
          )}
          {open ? (
            <Form
              aria-label={`${label} connection`}
              onSubmit={(event) => {
                event.preventDefault()
                const file = draft.static_config_path?.trim()
                save.mutate(
                  { ...draft, url: draft.url.trim(), ...(file === undefined ? {} : { static_config_path: file }) },
                  {
                    // A removal that went through is done: the next save should
                    // keep whatever token is typed, not remove it again. Both
                    // token controls are locked while the save runs, so this
                    // clears only what was sent.
                    onSuccess: () => setDraft((d) => ({ ...d, bearer_token: '', clear_bearer_token: undefined })),
                  },
                )
              }}
            >
              <ChangeError error={save.error} />
              <Field name={`${name}-url`} label="Address" description="The API address, as this server reaches it.">
                <Input
                  className={`${width.full} font-mono`}
                  type="url"
                  value={draft.url}
                  onValueChange={(url) => setDraft((d) => ({ ...d, url }))}
                  required
                />
              </Field>
              <FieldRow>
                <Field name={`${name}-username`} label="User name" description="Only if the API asks for basic auth.">
                  <Input
                    className={width.name}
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
                    className={width.name}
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
                  className={width.full}
                  type="password"
                  autoComplete="new-password"
                  value={draft.bearer_token}
                  disabled={save.isPending || draft.clear_bearer_token === true}
                  onValueChange={(bearer_token) => setDraft((d) => ({ ...d, bearer_token }))}
                />
              </Field>
              {source.bearer_token_set ? (
                <Checkbox
                  label="Remove the saved token"
                  description="For an API that no longer asks for one."
                  checked={draft.clear_bearer_token === true}
                  disabled={save.isPending}
                  onCheckedChange={(checked) =>
                    setDraft((d) => ({ ...d, bearer_token: '', clear_bearer_token: checked === true }))
                  }
                />
              ) : null}
              {source.type === 'traefik' ? (
                <Field
                  name={`${name}-static-config`}
                  label="Static configuration file"
                  description="The file this Traefik loads its plugins from, in the folder of Middleware Manager's own Traefik static configuration. With more than one Traefik, revocations are counted as enforced only on those whose file loads HHF Technology's mtlswhitelist."
                >
                  <Input
                    className={`${width.full} font-mono`}
                    placeholder="traefik.yml"
                    value={draft.static_config_path ?? ''}
                    onValueChange={(static_config_path) => setDraft((d) => ({ ...d, static_config_path }))}
                  />
                </Field>
              ) : null}
              <Form.Actions className="flex-wrap">
                <Button
                  type="button"
                  appearance="secondary"
                  className="mr-auto"
                  disabled={test.isPending}
                  onClick={() => test.mutate()}
                >
                  Test the saved connection
                </Button>
                <Button type="submit" appearance="secondary" disabled={save.isPending || draft.url.trim() === ''}>
                  Save {label} settings
                </Button>
              </Form.Actions>
            </Form>
          ) : null}
          {open ? <ConnectionResult test={test} /> : null}
        </div>
      </ContentBlock.Content>
    </ContentBlock>
  )
}
