import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { ListChecks } from 'lucide-react'

import { keys } from '@/api/keys'
import { mtlsApi, type WhitelistDefaults as Defaults } from '@/api/mtls'
import { ChangeError } from '@/components/ChangeError'
import { FieldRow } from '@/components/FieldRow'
import { useProblems, type Problems } from '@/components/useProblems'
import { QueryState } from '@/components/QueryState'
import { Button } from '@/design-system/components/Button'
import { ContentBlock } from '@/design-system/components/ContentBlock'
import { Field } from '@/design-system/components/Field'
import { Form } from '@/design-system/components/Form'
import { Input } from '@/design-system/components/Input'
import { TextArea } from '@/design-system/components/TextArea'
import { formatHeaderLines, parseHeaderLines } from '@/lib/headers'
import { parseStringMap, prettyStored } from '@/lib/json'
import { parseMTLSRules } from '@/lib/mtlsPolicy'
import { width } from '@/lib/widths'

import { useChange } from '../../shared/useChange'

export type DefaultsResult =
  | { ok: true; value: Defaults }
  | { ok: false; problems: Problems<'rules' | 'request_headers' | 'refresh_interval'> }

type Draft = Omit<Defaults, 'refresh_interval'> & { refresh_interval: string }

/**
 * Reads the form back into what the server stores: the rules as JSON text,
 * the headers written as Name: value lines turned into a JSON object.
 */
export function readDefaults(draft: Draft | Defaults): DefaultsResult {
  const rules = parseMTLSRules(draft.rules)
  const headers = parseHeaderLines(draft.request_headers)
  const seconds = String(draft.refresh_interval).trim()
  const refreshOK = /^\d+$/.test(seconds) && Number(seconds) <= 9223372036
  if (!rules.ok || !headers.ok || !refreshOK) {
    return {
      ok: false,
      problems: {
        rules: rules.ok ? undefined : rules.error,
        request_headers: headers.ok ? undefined : headers.error,
        refresh_interval: refreshOK ? undefined : 'Enter a whole number of seconds from 0 to 9223372036.',
      },
    }
  }
  return {
    ok: true,
    value: {
      ...draft,
      refresh_interval: Number(seconds),
      rules: draft.rules.trim() === '' ? '' : JSON.stringify(rules.value),
      request_headers: Object.keys(headers.headers).length === 0 ? '' : JSON.stringify(headers.headers),
    },
  }
}

function DefaultsForm({ initial }: { initial: Defaults }) {
  const [draft, setDraft] = useState<Draft>({
    ...initial,
    refresh_interval: String(initial.refresh_interval),
    rules: prettyStored(initial.rules, ''),
    request_headers: formatHeaderLines(parseStringMap(initial.request_headers)),
  })
  const problems = useProblems<keyof Defaults>()
  const save = useChange((next: Defaults) => mtlsApi.setWhitelistDefaults(next), {
    invalidate: [keys.mtls.whitelist, keys.system.proxyStatus],
    success: 'Default rules saved',
  })
  const set =
    <K extends keyof Draft>(key: K) =>
    (value: Draft[K]) => {
      setDraft((d) => ({ ...d, [key]: value }))
      problems.clear(key)
    }

  return (
    <Form
      aria-label="Default certificate rules"
      onSubmit={(event) => {
        event.preventDefault()
        const result = readDefaults(draft)
        if (!result.ok) {
          problems.report(result.problems)
          return
        }
        save.mutate(result.value)
      }}
    >
      <ChangeError error={save.error} />
      <Field
        name="default-rules"
        label="Rules"
        description="A JSON list of mtlswhitelist rules every resource with mutual TLS starts from."
        {...problems.field('rules')}
      >
        <TextArea rows={6} className={`${width.full} font-mono`} value={draft.rules} onValueChange={set('rules')} />
      </Field>
      <Field
        name="default-headers"
        label="Headers to pass on"
        description="One per line, as Name: value. Values can use certificate fields, such as [[.Cert.Subject.CommonName]]."
        {...problems.field('request_headers')}
      >
        <TextArea
          rows={4}
          className={`${width.full} font-mono`}
          value={draft.request_headers}
          onValueChange={set('request_headers')}
        />
      </Field>
      <FieldRow>
        <Field name="default-reject" label="Message when refused">
          <Input className={width.full} value={draft.reject_message} onValueChange={set('reject_message')} />
        </Field>
        <Field
          name="default-refresh"
          label="Refresh external data every, in seconds"
          description="Set to 0 to omit the refresh interval."
          {...problems.field('refresh_interval')}
        >
          <Input className={width.number} inputMode="numeric" value={draft.refresh_interval} onValueChange={set('refresh_interval')} />
        </Field>
      </FieldRow>
      <Form.Actions>
        <Button type="submit" appearance="secondary" disabled={save.isPending}>
          Save default rules
        </Button>
      </Form.Actions>
    </Form>
  )
}

/** The rules a resource with mutual TLS uses unless it sets its own. */
export function WhitelistDefaults() {
  const defaults = useQuery({ queryKey: keys.mtls.whitelist, queryFn: mtlsApi.whitelistDefaults })
  return (
    <ContentBlock headingLevel={2}>
      <ContentBlock.Header icon={ListChecks}>Default certificate rules</ContentBlock.Header>
      <ContentBlock.Content>
        <QueryState query={defaults} label="the default rules" rows={3}>
          {(data) => <DefaultsForm initial={data} />}
        </QueryState>
      </ContentBlock.Content>
    </ContentBlock>
  )
}
