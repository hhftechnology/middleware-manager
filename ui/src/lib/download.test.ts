import { afterEach, describe, expect, it, vi } from 'vitest'

import { saveFile } from './download'

const create = URL.createObjectURL
const revoke = URL.revokeObjectURL

afterEach(() => {
  URL.createObjectURL = create
  URL.revokeObjectURL = revoke
  vi.restoreAllMocks()
})

describe('saveFile', () => {
  it('presses a link for the file, leaves nothing in the page and releases the last file at the next save', () => {
    let count = 0
    URL.createObjectURL = () => `blob:file-${++count}`
    const released: string[] = []
    URL.revokeObjectURL = (url: string) => {
      released.push(url)
    }
    const pressed: { href: string; download: string }[] = []
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
      pressed.push({ href: this.href, download: this.download })
    })
    saveFile(new Blob(['a']), 'one.p12')
    saveFile(new Blob(['b']), 'two.p12')
    expect(pressed).toEqual([
      { href: 'blob:file-1', download: 'one.p12' },
      { href: 'blob:file-2', download: 'two.p12' },
    ])
    expect(released).toEqual(['blob:file-1'])
    expect(document.querySelector('a[download]')).toBeNull()
  })
})
