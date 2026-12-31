// Runs the UI rules over every application source file and stylesheet.
// The vendored design system is the source of the rules and is not scanned.
import { readFileSync, readdirSync } from 'node:fs'
import { join, relative } from 'node:path'

import { checkBrandTokens, checkSource, colourRules } from './ui-rules.mjs'
import { MANIFEST, verifyYads } from './yads-verify.mjs'

const ROOT = new URL('..', import.meta.url).pathname
const SRC = join(ROOT, 'src')
const ENTRY = join(SRC, 'main.tsx')
const STYLESHEET = join(SRC, 'index.css')
const BRAND = join(SRC, 'brand.css')
const ENTRY_CSS = '@import "./design-system/styles/theme.css";\n@import "./brand.css";'
const rules = colourRules(readFileSync(join(SRC, 'design-system/styles/theme.css'), 'utf8'))

function walk(dir) {
  return readdirSync(dir, { withFileTypes: true }).flatMap((e) => {
    const p = join(dir, e.name)
    if (e.isDirectory()) return e.name === 'design-system' ? [] : walk(p)
    return [p]
  })
}

const all = walk(SRC)
const sources = all.filter((p) => /\.tsx?$/.test(p) && !/\.test\.tsx?$/.test(p) && !p.endsWith('.d.ts'))
const hits = sources.flatMap((p) => checkSource(relative(ROOT, p), readFileSync(p, 'utf8'), rules, { entry: p === ENTRY }))

for (const css of all.filter((p) => p.endsWith('.css') && p !== STYLESHEET && p !== BRAND)) {
  hits.push(`${relative(ROOT, css)}:1  extra stylesheet, style through the design system instead`)
}
const entryCss = readFileSync(STYLESHEET, 'utf8').replaceAll('\r\n', '\n').replace(/\/\*[\s\S]*?\*\//g, '').trim()
if (entryCss !== ENTRY_CSS) {
  hits.push('src/index.css:1  the stylesheet may only import the design system theme and the brand colours')
}
hits.push(...checkBrandTokens(relative(ROOT, BRAND), readFileSync(BRAND, 'utf8')))
const yads = join(SRC, 'design-system')
hits.push(...verifyYads(yads, JSON.parse(readFileSync(join(yads, MANIFEST), 'utf8'))).map((hit) => `src/design-system/${hit}`))

if (hits.length > 0) {
  console.error('The UI must be styled through the design system only:')
  for (const h of hits) console.error(`  ${h}`)
  process.exit(1)
}
console.log(`UI rules passed on ${sources.length} files.`)
