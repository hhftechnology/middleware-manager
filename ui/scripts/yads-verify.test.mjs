import assert from 'node:assert/strict'
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { test } from 'node:test'

import { verifyYads } from './yads-verify.mjs'

// `printf 'hello\n' | git hash-object --stdin`, and the same for 'patched\n'.
const HELLO = 'ce013625030ba8dba906f756967f9e9ca394464a'
const PATCHED = '893adcd31e963b01dfbbcfe3ec58a008f0d81201'

function vendored(t, files) {
  const dir = mkdtempSync(join(tmpdir(), 'yads-'))
  t.after(() => rmSync(dir, { recursive: true }))
  for (const [path, text] of Object.entries(files)) {
    mkdirSync(dirname(join(dir, path)), { recursive: true })
    writeFileSync(join(dir, path), text)
  }
  return dir
}

const manifest = (over = {}) => ({ files: { 'lib/a.ts': HELLO }, patches: {}, ...over })

test('an exact copy of upstream passes', (t) => {
  assert.deepEqual(verifyYads(vendored(t, { 'lib/a.ts': 'hello\n' }), manifest()), [])
})

test('a Windows checkout of the same file passes', (t) => {
  assert.deepEqual(verifyYads(vendored(t, { 'lib/a.ts': 'hello\r\n' }), manifest()), [])
})

test('an edited file is refused', (t) => {
  assert.deepEqual(verifyYads(vendored(t, { 'lib/a.ts': 'hello!\n' }), manifest()), [
    'lib/a.ts  differs from upstream Yads, undo the edit or record it as a patch',
  ])
})

test('a missing file is refused', (t) => {
  assert.deepEqual(verifyYads(vendored(t, {}), manifest()), ['lib/a.ts  is in the manifest but not on disk'])
})

test('a file upstream does not have is refused', (t) => {
  assert.deepEqual(verifyYads(vendored(t, { 'lib/a.ts': 'hello\n', 'lib/own.ts': 'hello\n' }), manifest()), [
    'lib/own.ts  is not from Yads, keep app code outside the design system',
  ])
})

test('a recorded patch passes, and only as recorded', (t) => {
  const patches = { 'lib/a.ts': { hash: PATCHED, reason: 'Phones need it.' } }
  assert.deepEqual(verifyYads(vendored(t, { 'lib/a.ts': 'patched\n' }), manifest({ patches })), [])
  assert.deepEqual(verifyYads(vendored(t, { 'lib/a.ts': 'patched more\n' }), manifest({ patches })), [
    'lib/a.ts  differs from its recorded patch',
  ])
})

test('a patch without a reason, or for an unknown file, is refused', (t) => {
  const dir = vendored(t, { 'lib/a.ts': 'patched\n' })
  assert.deepEqual(verifyYads(dir, manifest({ patches: { 'lib/a.ts': { hash: PATCHED, reason: ' ' } } })), [
    'lib/a.ts  is patched without a reason',
  ])
  assert.deepEqual(
    verifyYads(vendored(t, { 'lib/a.ts': 'hello\n' }), manifest({ patches: { 'lib/b.ts': { hash: PATCHED, reason: 'x' } } })),
    ['lib/b.ts  is patched but not in the manifest'],
  )
})

// `printf '// See NOTES.md\n' | git hash-object --stdin`.
test('a comment that points at a notes file we do not ship is refused', (t) => {
  const files = { 'lib/a.ts': 'ef8b9e054bc336fe8f83e64194c1324fca638d43' }
  assert.deepEqual(verifyYads(vendored(t, { 'lib/a.ts': '// See NOTES.md\n' }), manifest({ files })), [
    'lib/a.ts  points at NOTES.md, which is not here, reword it and record the patch',
  ])
})
