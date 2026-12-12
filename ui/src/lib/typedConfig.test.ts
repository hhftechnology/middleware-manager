import { describe, expect, it } from 'vitest'

import type { TypeInfo } from './middlewareTypes'
import { chooseType, draftOf, readTypedDraft, typeOptions, type TypedConfigDraft } from './typedConfig'

const types: Record<string, TypeInfo> = {
  headers: { label: 'Headers', description: 'Adds headers.', example: { customRequestHeaders: { 'X-A': '1' } } },
  retry: { label: 'Retry', description: 'Retries.', example: { attempts: 3 } },
}

const blank: TypedConfigDraft = { name: '', type: null, configText: '', edited: false }

describe('draftOf', () => {
  it('starts blank for something new', () => {
    expect(draftOf(null)).toEqual(blank)
  })

  it('starts from a saved value, counted as edited so its config is kept', () => {
    expect(draftOf({ name: 'r', type: 'retry', config: { attempts: 1 } })).toEqual({
      name: 'r',
      type: 'retry',
      configText: '{\n  "attempts": 1\n}',
      edited: true,
    })
  })
})

describe('chooseType', () => {
  it.each([
    {
      name: 'fills the example when nothing was written',
      draft: blank,
      type: 'retry',
      want: { ...blank, type: 'retry', configText: '{\n  "attempts": 3\n}' },
    },
    {
      name: 'keeps what the person wrote',
      draft: { ...blank, configText: '{"mine":1}', edited: true },
      type: 'retry',
      want: { ...blank, type: 'retry', configText: '{"mine":1}', edited: true },
    },
    {
      name: 'an unknown type has no example',
      draft: blank,
      type: 'mystery',
      want: { ...blank, type: 'mystery' },
    },
  ])('$name', ({ draft, type, want }) => {
    expect(chooseType(draft, type, types)).toEqual(want)
  })
})

describe('readTypedDraft', () => {
  it.each([
    {
      name: 'every problem at once',
      draft: { ...blank, name: '  ', configText: '[]' },
      want: {
        ok: false,
        problems: {
          name: 'Give it a name.',
          type: 'Choose a type.',
          config: 'The configuration must be a JSON object, written between { and }.',
        },
      },
    },
    {
      name: 'only the name',
      draft: { ...blank, type: 'retry', configText: '{}' },
      want: { ok: false, problems: { name: 'Give it a name.' } },
    },
    {
      name: 'a good draft, trimmed',
      draft: { ...blank, name: ' r ', type: 'retry', configText: '{"attempts":2}' },
      want: { ok: true, value: { name: 'r', type: 'retry', config: { attempts: 2 } } },
    },
  ])('$name', ({ draft, want }) => {
    expect(readTypedDraft(draft)).toEqual(want)
  })
})

describe('typeOptions', () => {
  it.each([
    { current: null, want: ['headers', 'retry'] },
    { current: 'retry', want: ['headers', 'retry'] },
    { current: 'legacyThing', want: ['headers', 'retry', 'legacyThing'] },
  ])('offers the types with current=$current', ({ current, want }) => {
    expect(typeOptions(types, current).map((option) => option.value)).toEqual(want)
  })
})
