import { useState, type ReactNode } from 'react'

import { FieldRow } from '@/components/FieldRow'
import { Button } from '@/design-system/components/Button'
import { Field } from '@/design-system/components/Field'
import { Form } from '@/design-system/components/Form'
import { Input } from '@/design-system/components/Input'
import { Select } from '@/design-system/components/Select'
import { TextArea } from '@/design-system/components/TextArea'
import { formatJson } from '@/lib/json'
import type { TypeInfo } from '@/lib/middlewareTypes'
import { width } from '@/lib/widths'
import {
  chooseType,
  draftOf,
  readTypedDraft,
  typeOptions,
  type TypedConfig,
} from '@/lib/typedConfig'

import { ChangeError } from './ChangeError'
import { useProblems } from './useProblems'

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

/**
 * A name, a type and its configuration as JSON: the form behind both
 * middlewares and custom services. The form checks its own fields on send,
 * so every problem is named at once in plain words rather than by the
 * browser one field at a time.
 */
export function TypedConfigForm(props: TypedConfigFormProps) {
  const { noun, types, initial, submitLabel, pending, error, onSubmit, extraActions } = props
  const [draft, setDraft] = useState(() => draftOf(initial))
  const problems = useProblems<'name' | 'type' | 'config'>()
  const info = draft.type === null ? undefined : types[draft.type]

  const submit = () => {
    const result = readTypedDraft(draft)
    if (!result.ok) {
      problems.report(result.problems)
      return
    }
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
      <FieldRow>
        <Field name="name" label="Name" {...problems.field('name')}>
          <Input
            className={width.full}
            value={draft.name}
            onValueChange={(name) => {
              setDraft((d) => ({ ...d, name }))
              problems.clear('name')
            }}
          />
        </Field>
        <Field
          name="type"
          label="Type"
          nativeLabel={false}
          description={info?.description}
          {...problems.field('type')}
        >
          <Select
            className={width.full}
            placeholder="Choose a type"
            value={draft.type}
            onValueChange={(value) => {
              if (typeof value !== 'string') return
              setDraft((d) => chooseType(d, value, types))
              problems.clear('type')
              problems.clear('config')
            }}
          >
            {typeOptions(types, draft.type).map((option) => (
              <Select.Item key={option.value} value={option.value}>
                {option.label}
              </Select.Item>
            ))}
          </Select>
        </Field>
      </FieldRow>
      <Field
        name="config"
        label="Configuration"
        description="The Traefik settings for this type, as a JSON object."
        {...problems.field('config')}
      >
        <TextArea
          rows={12}
          className={`${width.full} font-mono`}
          value={draft.configText}
          onValueChange={(configText) => {
            setDraft((d) => ({ ...d, configText, edited: true }))
            problems.clear('config')
          }}
        />
      </Field>
      <Form.Actions>
        {/* A destructive action, such as Delete, starts the row, away from Save. */}
        {extraActions ? <div className="mr-auto flex gap-2">{extraActions}</div> : null}
        {info ? (
          <Button
            type="button"
            appearance="ghost"
            onClick={() => {
              setDraft((d) => ({ ...d, configText: formatJson(info.example), edited: false }))
              problems.clear('config')
            }}
          >
            Use the example
          </Button>
        ) : null}
        <Button type="submit" disabled={pending}>
          {submitLabel}
        </Button>
      </Form.Actions>
    </Form>
  )
}
