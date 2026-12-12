import { describe, expect, it } from 'vitest'

import { formatJson, parseList, parseObject, parseStringMap, prettyStored } from './json'

describe('formatJson', () => {
  it.each([
    [{ a: 1 }, '{\n  "a": 1\n}'],
    [null, '{}'],
    [undefined, '{}'],
  ])('formats %j', (value, want) => {
    expect(formatJson(value)).toBe(want)
  })
})

describe('parseObject', () => {
  it.each([
    { text: '', want: { ok: true, value: {} } },
    { text: '  {"a": 1} ', want: { ok: true, value: { a: 1 } } },
    { text: '[1]', want: { ok: false, error: 'The configuration must be a JSON object, written between { and }.' } },
    { text: 'null', want: { ok: false, error: 'The configuration must be a JSON object, written between { and }.' } },
    { text: '3', want: { ok: false, error: 'The configuration must be a JSON object, written between { and }.' } },
  ])('reads $text', ({ text, want }) => {
    expect(parseObject(text)).toEqual(want)
  })

  it('names the JSON error', () => {
    expect(parseObject('{bad')).toEqual({ ok: false, error: expect.stringMatching(/^This is not valid JSON: /) })
  })
})

describe('parseStringMap', () => {
  it.each([
    { text: '', want: {} },
    { text: '{"X-A":"1","X-B":2}', want: { 'X-A': '1' } },
    { text: '[]', want: {} },
    { text: 'null', want: {} },
    { text: '{broken', want: {} },
  ])('reads $text', ({ text, want }) => {
    expect(parseStringMap(text)).toEqual(want)
  })
})

describe('parseList', () => {
  it.each([
    { text: '', want: { ok: true, value: [] } },
    { text: '[{"type":"IPRange"}]', want: { ok: true, value: [{ type: 'IPRange' }] } },
    { text: '{}', want: { ok: false, error: 'The rules must be a JSON list, written between [ and ].' } },
  ])('reads $text', ({ text, want }) => {
    expect(parseList(text)).toEqual(want)
  })

  it('names the JSON error', () => {
    expect(parseList('[oops')).toEqual({ ok: false, error: expect.stringMatching(/^This is not valid JSON: /) })
  })
})

describe('prettyStored', () => {
  it.each([
    { text: '', want: '[]' },
    { text: '[1,2]', want: '[\n  1,\n  2\n]' },
    { text: 'not json', want: 'not json' },
  ])('shows $text', ({ text, want }) => {
    expect(prettyStored(text, '[]')).toBe(want)
  })
})
