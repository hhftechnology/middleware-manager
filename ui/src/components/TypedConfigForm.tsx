import { useState, type ReactNode } from 'react'

import { Button } from '@/design-system/components/Button'
import { Field } from '@/design-system/components/Field'
import { Form } from '@/design-system/components/Form'
import { Input } from '@/design-system/components/Input'
import { Select } from '@/design-system/components/Select'
import { TextArea } from '@/design-system/components/TextArea'
import { formatJson } from '@/lib/json'
import type { TypeInfo } from '@/lib/middlewareTypes'
import {
  chooseType,
  draftOf,
  readTypedDraft,
  typeOptions,
  type DraftProblems,
  type TypedConfig,
} from '@/lib/typedConfig'

import { ChangeError } from './ChangeError'

export interface TypedConfigFormProps {
  /** What is being made, in words, such as "Middleware". Names the form for screen readers. */
  noun: string
  types: Record<string, TypeInfo>
  initial: TypedConfig | null
  submitLabel: string
  pending: boolean
  error: unknown
  onSubmit: (value: TypedConfig) => void
  /** Anything else the form offers, shown beside the save button. */
  extraActions?: ReactNode
}

/** A name, a type and its configuration as JSON: the form behind both middlewares and custom services. */
export function TypedConfigForm(props: TypedConfigFormProps) {
  const { noun, types, initial, submitLabel, pending, error, onSubmit, extraActions } = props
  const [draft, setDraft] = useState(() => draftOf(initial))
  const [problems, setProblems] = useState<DraftProblems>({})
  const info = draft.type === null ? undefined : types[draft.type]

  const submit = () => {
    const result = readTypedDraft(draft)
    if (!result.ok) {
      setProblems(result.problems)
      return
    }
    setProblems({})
    onSubmit(result.value)
  }

  return (
    <Form
      aria-label={noun}
      onSubmit={(event) => {
        event.preventDefault()
        submit()
      }}
    >
      <ChangeError error={error} />
      <Form.Row>
        <Field name="name" label="Name" error={problems.name} invalid={problems.name !== undefined}>
          <Input value={draft.name} onValueChange={(name) => setDraft((d) => ({ ...d, name }))} required />
        </Field>
        <Field
          name="type"
          label="Type"
          nativeLabel={false}
          description={info?.description}
          error={problems.type}
          invalid={problems.type !== undefined}
        >
          <Select
            placeholder="Choose a type"
            value={draft.type}
            onValueChange={(value) => {
              if (typeof value === 'string') setDraft((d) => chooseType(d, value, types))
            }}
            required
          >
            {typeOptions(types, draft.type).map((option) => (
              <Select.Item key={option.value} value={option.value}>
                {option.label}
              </Select.Item>
            ))}
          </Select>
        </Field>
      </Form.Row>
      <Field
        name="config"
        label="Configuration"
        description="The Traefik settings for this type, as a JSON object."
        error={problems.config}
        invalid={problems.config !== undefined}
      >
        <TextArea
          rows={12}
          className="font-mono"
          value={draft.configText}
          onValueChange={(configText) => setDraft((d) => ({ ...d, configText, edited: true }))}
        />
      </Field>
      <Form.Actions>
        {info ? (
          <Button
            type="button"
            appearance="ghost"
            onClick={() => setDraft((d) => ({ ...d, configText: formatJson(info.example), edited: false }))}
          >
            Use the example
          </Button>
        ) : null}
        {extraActions}
        <Button type="submit" disabled={pending}>
          {submitLabel}
        </Button>
      </Form.Actions>
    </Form>
  )
}
