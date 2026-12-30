import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { FileCog } from 'lucide-react'

import { keys } from '@/api/keys'
import { pluginsApi, type StaticConfig } from '@/api/plugins'
import { ChangeError } from '@/components/ChangeError'
import { QueryState } from '@/components/QueryState'
import { Banner } from '@/design-system/components/Banner'
import { Button } from '@/design-system/components/Button'
import { ContentBlock } from '@/design-system/components/ContentBlock'
import { Field } from '@/design-system/components/Field'
import { Form } from '@/design-system/components/Form'
import { Input } from '@/design-system/components/Input'
import { staticConfigNotice } from '@/lib/plugins'
import { width } from '@/lib/widths'

import { useChange } from '../shared/useChange'

function PathForm({ initial }: { initial: string }) {
  const [path, setPath] = useState(initial)
  const save = useChange((next: string) => pluginsApi.setConfigPath(next), {
    invalidate: [keys.plugins.all],
    success: 'Traefik static configuration path saved',
  })
  return (
    <Form
      aria-label="Traefik static configuration"
      onSubmit={(event) => {
        event.preventDefault()
        save.mutate(path.trim())
      }}
    >
      <ChangeError error={save.error} />
      <Field
        name="static-config-path"
        label="Static configuration file"
        description="The traefik.yml that plugins are added to, as this server sees the path."
      >
        <Input className={`${width.full} font-mono`} value={path} onValueChange={setPath} required />
      </Field>
      <Form.Actions>
        <Button type="submit" appearance="secondary" disabled={save.isPending || path.trim() === ''}>
          Save path
        </Button>
      </Form.Actions>
    </Form>
  )
}

/**
 * Saves a file found beside the configured path as the path. Until then the
 * server lists its plugins but neither writes to it nor lets it vouch for the
 * mtlswhitelist build Traefik loads, as it may be another Traefik's file.
 */
function UseFoundFile({ path }: { path: string }) {
  const confirm = useChange(() => pluginsApi.setConfigPath(path), {
    invalidate: [keys.plugins.all],
    success: `Using ${path} as Traefik's static configuration`,
  })
  return (
    <div className="flex flex-col gap-2">
      <ChangeError error={confirm.error} />
      <Button appearance="secondary" size="small" disabled={confirm.isPending} onClick={() => confirm.mutate(undefined)}>
        Use this file
      </Button>
    </div>
  )
}

/** The path form, with what the server found at that path. */
function PathStatus({ config }: { config: StaticConfig }) {
  const notice = staticConfigNotice(config)
  const found = config.status === 'discovered' ? config.effectivePath : undefined
  return (
    <div className="flex flex-col gap-4">
      {notice ? (
        <Banner type={notice.type} title={notice.title} action={found ? <UseFoundFile path={found} /> : undefined}>
          {notice.body}
        </Banner>
      ) : null}
      <PathForm key={config.path} initial={config.path} />
    </div>
  )
}

/** Where installing a plugin writes to. */
export function PluginPathBlock() {
  const path = useQuery({ queryKey: keys.plugins.configPath, queryFn: pluginsApi.configPath })
  return (
    <ContentBlock headingLevel={2}>
      <ContentBlock.Header icon={FileCog}>Traefik static configuration</ContentBlock.Header>
      <ContentBlock.Content>
        <QueryState query={path} label="the configuration path" rows={1}>
          {(value) => <PathStatus config={value} />}
        </QueryState>
      </ContentBlock.Content>
    </ContentBlock>
  )
}
