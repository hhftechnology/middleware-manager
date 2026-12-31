// Checks the vendored Yads files against YADS-MANIFEST.json, which holds
// git's own hash of each file at the pinned upstream commit. A file is either
// exactly upstream's or a patch recorded with its hash and the reason for it.
import { createHash } from 'node:crypto'
import { existsSync, readFileSync, readdirSync } from 'node:fs'
import { join } from 'node:path'

export const MANIFEST = 'YADS-MANIFEST.json'

/** The hash git gives a file, with the line endings the repository stores. */
function blobHash(path) {
  const content = Buffer.from(readFileSync(path, 'utf8').replaceAll('\r\n', '\n'))
  return createHash('sha1').update(`blob ${content.length}\0`).update(content).digest('hex')
}

/** The Markdown file a source file mentions. None is vendored, so the pointer leads nowhere. */
function missingNotes(path) {
  return /[\w-]+\.md\b/.exec(readFileSync(path, 'utf8'))?.[0]
}

function walk(dir, under = '') {
  return readdirSync(join(dir, under), { withFileTypes: true }).flatMap((entry) => {
    const path = under ? `${under}/${entry.name}` : entry.name
    return entry.isDirectory() ? walk(dir, path) : [path]
  })
}

/** Every way the folder differs from its manifest, as readable messages. */
export function verifyYads(dir, { files, patches }) {
  const hits = []
  for (const [path, upstream] of Object.entries(files)) {
    const patch = patches[path]
    if (patch && !patch.reason?.trim()) hits.push(`${path}  is patched without a reason`)
    if (!existsSync(join(dir, path))) hits.push(`${path}  is in the manifest but not on disk`)
    else if (blobHash(join(dir, path)) !== (patch?.hash ?? upstream)) {
      hits.push(
        patch
          ? `${path}  differs from its recorded patch`
          : `${path}  differs from upstream Yads, undo the edit or record it as a patch`,
      )
    }
  }
  for (const path of Object.keys(patches)) if (!(path in files)) hits.push(`${path}  is patched but not in the manifest`)
  for (const path of walk(dir)) {
    if (path !== MANIFEST && !(path in files)) hits.push(`${path}  is not from Yads, keep app code outside the design system`)
    const notes = path === MANIFEST ? undefined : missingNotes(join(dir, path))
    if (notes) hits.push(`${path}  points at ${notes}, which is not here, reword it and record the patch`)
  }
  return hits
}
