import { describe, expect, it } from 'vitest'

import { makeResource } from '@/test/fixtures'

import { draftFrom, readDraft } from './MTLSRulesForm'

const blank = draftFrom(makeResource())

describe('mTLS policy fields', () => {
  it.each(['0', '-2m', '0s', '1', '5d', '0h0m0s', '9223372037s'])('rejects refresh %s', (refresh) => {
    expect(readDraft({ ...blank, refresh })).toMatchObject({ ok: false, problems: { refresh: expect.any(String) } })
  })

  it.each(['', '30s', '1h1m30.5s', '250ms', '.5m'])('accepts refresh %s', (refresh) => {
    expect(readDraft({ ...blank, refresh })).toMatchObject({ ok: true, input: { refresh_interval: refresh } })
  })

  it.each(['[null]', '[{"type":"allowAll"}]', '[{"type":"ipRange","ranges":[]}]', '[{"type":"header","headers":{"X":""}}]'])(
    'rejects invalid rules %s',
    (rules) => {
      expect(readDraft({ ...blank, rules })).toMatchObject({ ok: false, problems: { rules: expect.any(String) } })
    },
  )

  it.each([
    { dataKey: 'x' },
    { url: 'not a URL' },
    { url: 'https://user:password@policy.example.org' },
    { url: 'https://policy.example.org', skipTlsVerify: true },
    { url: 'https://policy.example.org', headers: { X: 1 } },
    { url: 'https://policy.example.org', caFile: 1 },
  ])('rejects invalid external data %j', (value) => {
    expect(readDraft({ ...blank, external: JSON.stringify(value) })).toMatchObject({
      ok: false,
      problems: { external: expect.any(String) },
    })
  })

  it('keeps private HTTPS endpoints, policy templates and nested rules', () => {
    const external = { url: 'https://policy.example.org', dataKey: 'subkey', headers: {}, caFile: '/ca.pem' }
    const rules = [{ type: 'anyOf', rules: [{ type: 'ipRange', ranges: ['[[ .data ]]'] }] }]
    expect(readDraft({ ...blank, external: JSON.stringify(external), rules: JSON.stringify(rules) })).toMatchObject({
      ok: true,
      input: { external_data: external, rules },
    })
    expect(readDraft({ ...blank, external: '{"headers":{}}' }).ok).toBe(true)
  })
})
