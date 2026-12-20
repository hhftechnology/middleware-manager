import { describe, expect, it } from 'vitest'

import { staticConfigSchema } from './plugins'

describe('plugins api', () => {
  it('reads a static configuration status it does not know as an error', () => {
    expect(staticConfigSchema.safeParse({ path: '/x.yml', status: 'sideways' }).success).toBe(false)
    expect(staticConfigSchema.safeParse({ path: '/x.yml' }).success).toBe(true)
  })
})
