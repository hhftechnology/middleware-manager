import { useState } from 'react'
import { KeyRound } from 'lucide-react'

import { keys } from '@/api/keys'
import { resourcesApi, type MTLSWhitelistInput, type Resource } from '@/api/resources'
import { ChangeError } from '@/components/ChangeError'
import { FieldRow } from '@/components/FieldRow'
import { useProblems, type Problems } from '@/components/useProblems'
import { Button } from '@/design-system/components/Button'
import { ContentBlock } from '@/design-system/components/ContentBlock'
import { Field } from '@/design-system/components/Field'
import { Form } from '@/design-system/components/Form'
import { Input } from '@/design-system/components/Input'
import { NumberInput } from '@/design-system/components/NumberInput'
import { TextArea } from '@/design-system/components/TextArea'
import { formatHeaderLines, parseHeaderLines } from '@/lib/headers'
import { parseStringMap, prettyStored } from '@/lib/json'
import { parseMTLSExternal, parseMTLSRules, validMTLSRefresh } from '@/lib/mtlsPolicy'
import { width } from '@/lib/widths'

import { useChange } from '../shared/useChange'

interface Draft {
  rules: string
  headers: string
  rejectMessage: string
  rejectCode: number | null
  refresh: string
  external: string
}

export type DraftResult =
  | { ok: true; input: MTLSWhitelistInput }
  | { ok: false; problems: Problems<'rules' | 'headers' | 'external' | 'refresh'> }

export function draftFrom(resource: Resource): Draft {
  return {
    rules: prettyStored(resource.mtls_rules, ''),
    headers: formatHeaderLines(parseStringMap(resource.mtls_request_headers)),
    rejectMessage: resource.mtls_reject_message,
    rejectCode: resource.mtls_reject_code > 0 ? resource.mtls_reject_code : 403,
    refresh: resource.mtls_refresh_interval,
    external: prettyStored(resource.mtls_external_data, ''),
  }
}

/** Checks every field at once, so a person sees all that needs fixing in one go. */
export function readDraft(draft: Draft): DraftResult {
  const rules = parseMTLSRules(draft.rules)
  const headers = parseHeaderLines(draft.headers)
  const external = parseMTLSExternal(draft.external)
  const refreshOK = validMTLSRefresh(draft.refresh)
  if (!rules.ok || !headers.ok || !external.ok || !refreshOK) {
    return {
      ok: false,
      problems: {
        rules: rules.ok ? undefined : rules.error,
        headers: headers.ok ? undefined : headers.error,
        external: external.ok ? undefined : external.error,
        refresh: refreshOK ? undefined : 'Enter a positive duration such as 30s or 5m, or leave it blank.',
      },
    }
  }
  return {
    ok: true,
    input: {
      rules: rules.value,
      request_headers: headers.headers,
      reject_message: draft.rejectMessage.trim(),
      reject_code: draft.rejectCode ?? 403,
      refresh_interval: draft.refresh.trim(),
      external_data: external.value,
    },
  }
}

/**
 * Which client certificates this resource lets in, on top of the shared
 * defaults. Empty fields fall back to the defaults on the Security screen.
 */
export function MTLSRulesForm({ resource, locked }: { resource: Resource; locked: boolean }) {
  const [draft, setDraft] = useState(() => draftFrom(resource))
  const problems = useProblems<keyof Draft>()
  const save = useChange((input: MTLSWhitelistInput) => resourcesApi.setMTLSWhitelist(resource.id, input), {
    invalidate: [keys.resources.all],
    success: 'Certificate rules saved',
  })
  const set =
    <K extends keyof Draft>(key: K) =>
    (value: Draft[K]) => {
      setDraft((current) => ({ ...current, [key]: value }))
      problems.clear(key)
    }

  const submit = () => {
    const result = readDraft(draft)
    if (!result.ok) {
      problems.report(result.problems)
      return
    }
    save.mutate(result.input)
  }

  return (
    <ContentBlock headingLevel={2}>
      <ContentBlock.Header icon={KeyRound}>Certificate rules</ContentBlock.Header>
      <ContentBlock.Content>
        <Form
          aria-label="Certificate rules"
          onSubmit={(event) => {
            event.preventDefault()
            submit()
          }}
        >
          <ChangeError error={save.error} />
          <Field
            name="mtls-rules"
            label="Rules"
            description="A JSON list of header, ipRange, allOf, anyOf or noneOf rules. Leave empty to use the shared defaults."
            {...problems.field('rules')}
          >
            <TextArea
              rows={6}
              className={`${width.full} font-mono`}
              value={draft.rules}
              onValueChange={set('rules')}
              disabled={locked}
            />
          </Field>
          <Field
            name="mtls-headers"
            label="Headers to pass on"
            description="One per line, as Name: value. Values can use certificate fields, such as [[.Cert.Subject.CommonName]]."
            {...problems.field('headers')}
          >
            <TextArea
              rows={3}
              className={`${width.full} font-mono`}
              value={draft.headers}
              onValueChange={set('headers')}
              disabled={locked}
            />
          </Field>
          <FieldRow>
            <Field name="mtls-reject-message" label="Message when refused">
              <Input className={width.full} value={draft.rejectMessage} onValueChange={set('rejectMessage')} disabled={locked} />
            </Field>
            <Field name="mtls-reject-code" label="Status code when refused">
              <NumberInput className={width.number}
                min={400}
                max={599}
                value={draft.rejectCode}
                onValueChange={set('rejectCode')}
                disabled={locked}
              />
            </Field>
          </FieldRow>
          <Field
            name="mtls-refresh"
            label="Refresh interval"
            description="How often external data is fetched again, such as 30m. Leave empty for the default."
            {...problems.field('refresh')}
          >
            <Input className={width.number} value={draft.refresh} onValueChange={set('refresh')} disabled={locked} />
          </Field>
          <Field
            name="mtls-external"
            label="External data"
            description="A JSON object with an HTTPS policy endpoint in the url field. Leave empty if you do not use one."
            {...problems.field('external')}
          >
            <TextArea
              rows={4}
              className={`${width.full} font-mono`}
              value={draft.external}
              onValueChange={set('external')}
              disabled={locked}
            />
          </Field>
          <Form.Actions>
            <Button type="submit" appearance="secondary" disabled={locked || save.isPending}>
              Save rules
            </Button>
          </Form.Actions>
        </Form>
      </ContentBlock.Content>
    </ContentBlock>
  )
}
