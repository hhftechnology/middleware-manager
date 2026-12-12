import { formatJson, parseObject, type JsonObject } from './json'
import type { TypeInfo } from './middlewareTypes'

/** What a middleware or a custom service is made of: a name, a type and its Traefik configuration. */
export interface TypedConfig {
  name: string
  type: string
  config: JsonObject
}

export interface TypedConfigDraft {
  name: string
  type: string | null
  configText: string
  /** Whether the person has written in the configuration since it was last filled in for them. */
  edited: boolean
}

export type DraftProblems = Partial<Record<'name' | 'type' | 'config', string>>

export type ReadResult = { ok: true; value: TypedConfig } | { ok: false; problems: DraftProblems }

export function draftOf(value: TypedConfig | null): TypedConfigDraft {
  if (value === null) return { name: '', type: null, configText: '', edited: false }
  return { name: value.name, type: value.type, configText: formatJson(value.config), edited: true }
}

/**
 * A new type brings its example with it, unless the person has already
 * written their own configuration, which is never thrown away.
 */
export function chooseType(draft: TypedConfigDraft, type: string, types: Record<string, TypeInfo>): TypedConfigDraft {
  const example = types[type]?.example
  if (draft.edited || example === undefined) return { ...draft, type }
  return { ...draft, type, configText: formatJson(example) }
}

/** Checks every field at once, so a person sees all that needs fixing in one go. */
export function readTypedDraft(draft: TypedConfigDraft): ReadResult {
  const problems: DraftProblems = {}
  const name = draft.name.trim()
  if (name === '') problems.name = 'Give it a name.'
  if (draft.type === null) problems.type = 'Choose a type.'
  const config = parseObject(draft.configText)
  if (!config.ok) problems.config = config.error
  if (draft.type === null || !config.ok || name === '') return { ok: false, problems }
  return { ok: true, value: { name, type: draft.type, config: config.value } }
}

/** The types to offer, keeping a stored type this UI does not know so it is not lost on save. */
export function typeOptions(
  types: Record<string, TypeInfo>,
  current: string | null,
): { value: string; label: string }[] {
  const options = Object.entries(types).map(([value, info]) => ({ value, label: info.label }))
  if (current !== null && !Object.hasOwn(types, current)) options.push({ value: current, label: current })
  return options
}
