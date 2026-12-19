import { describe, expect, it } from 'vitest'

import { pluginIconPath, staticConfigSchema } from './plugins'

describe('plugins api', () => {
  it('builds the icon path on this origin, with the id escaped', () => {
    expect(pluginIconPath('plugin-badger')).toBe('/api/plugins/catalogue/plugin-badger/icon')
    expect(pluginIconPath('a/../b c')).toBe('/api/plugins/catalogue/a%2F..%2Fb%20c/icon')
  })

  it('reads a static configuration status it does not know as an error', () => {
    expect(staticConfigSchema.safeParse({ path: '/x.yml', status: 'sideways' }).success).toBe(false)
    expect(staticConfigSchema.safeParse({ path: '/x.yml' }).success).toBe(true)
  })
})
