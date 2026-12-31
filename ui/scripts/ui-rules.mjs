// The rules that keep the UI on the design system. Two families here, and
// the Yads guide's own in yads-rules.mjs:
// colour rules (the design system's golden rule: paint with semantic tokens
// only) and structure rules (no inline styles, no one-off values, no
// overrides, no extra stylesheets, small files, no silenced checks). Only
// string literals and syntax are read, through the TypeScript parser, so a
// comment or rendered text that mentions a rule is never a hit.
import ts from 'typescript'

import { checkYadsClass, checkYadsNode, inClassName } from './yads-rules.mjs'

export const MAX_LINES = 400

const prefix =
  '(?:bg|text|border(?:-[xytrblse])?|ring|ring-offset|inset-ring|outline|fill|stroke|shadow|inset-shadow|drop-shadow|text-shadow|decoration|divide|accent|caret|from|via|to)'

/** Builds the colour rules from the theme's own primitive ramps and weights. */
export function colourRules(themeCss) {
  const ramps = [...new Set([...themeCss.matchAll(/^\s*--color-([a-z]+)-\d+:/gm)].map((m) => m[1]))]
  const primitive = `(?:(?:${ramps.join('|')})-\\d{2,3}|white|black)`
  const defined = new Set([...themeCss.matchAll(/^\s*--font-weight-([a-z]+):/gm)].map((m) => m[1]))
  const missing = ['thin', 'extralight', 'light', 'normal', 'medium', 'semibold', 'bold', 'extrabold', 'black'].filter(
    (w) => !defined.has(w),
  )
  return {
    primitiveUtility: new RegExp(`^${prefix}-${primitive}(?:/[\\w.%-]+)?$`),
    weight: missing.length ? new RegExp(`^font-(?:${missing.join('|')})$`) : null,
    primitiveVar: new RegExp(`--color-${primitive}(?![-\\w])`, 'g'),
  }
}

const tierVar = /--neutral-\d+(?![-\w])/g
const colourLiteral = /^\s*(?:#(?:[0-9a-f]{3,4}|[0-9a-f]{6}|[0-9a-f]{8})|(?:rgba?|hsla?|oklch|oklab|lab|lch)\(.*\))\s*$/i
const silenced = /(?:eslint|oxlint)-disable|@ts-ignore|@ts-expect-error|@ts-nocheck|\bTODO\b|\bFIXME\b|\bXXX\b/
const bannedCalls = new Set(['setTimeout', 'setInterval'])

function splitVariants(token) {
  const parts = []
  let depth = 0
  let start = 0
  for (let i = 0; i < token.length; i++) {
    const c = token[i]
    if (c === '[' || c === '(') depth++
    else if (c === ']' || c === ')') depth--
    else if (c === ':' && depth === 0) {
      parts.push(token.slice(start, i))
      start = i + 1
    }
  }
  return { variants: parts, utility: token.slice(start) }
}

// A string is read as a list of class names when every word is made of the
// characters class names use and at least one carries a variant or a dash.
// Prose such as "Saved!" or "Could not reach the server." is not one.
function isClassList(tokens) {
  return (
    tokens.length > 0 &&
    tokens.every((t) => /^[a-z0-9!:\-[\]()/._%#=&>@*]+$/.test(t)) &&
    tokens.some((t) => /[-:]/.test(t))
  )
}

/** Every rule a string literal can break, as readable messages. */
export function checkString(text, rules, { classes = false } = {}) {
  const hits = []
  for (const m of text.matchAll(rules.primitiveVar)) hits.push(`primitive colour variable ${m[0]}`)
  for (const m of text.matchAll(tierVar)) hits.push(`neutral tier variable ${m[0]}`)
  if (colourLiteral.test(text)) hits.push(`literal colour ${text.trim()}`)
  const tokens = text.split(/\s+/).filter(Boolean)
  if (!classes && !isClassList(tokens)) return hits
  for (const token of tokens) {
    const { variants, utility } = splitVariants(token)
    if (utility.startsWith('!') || utility.endsWith('!')) hits.push(`important override ${token}`)
    const bare = utility.replace(/^!|!$/g, '')
    if (/\[[^\]]*\]/.test(token) || /^[a-z-]+-\(/.test(bare)) hits.push(`one-off value ${token}`)
    if (variants.includes('dark')) hits.push(`dark: override ${token}`)
    if (rules.primitiveUtility.test(bare)) hits.push(`primitive utility ${token}`)
    if (rules.weight?.test(bare)) hits.push(`undefined font weight ${token}`)
    hits.push(...checkYadsClass(bare, token))
  }
  return hits
}

function isRenderedText(node) {
  let n = node
  if (ts.isTemplateHead(n) || ts.isTemplateMiddle(n) || ts.isTemplateTail(n)) {
    while (!ts.isTemplateExpression(n)) n = n.parent
  }
  const parent = n.parent
  return !!parent && ts.isJsxExpression(parent) && (ts.isJsxElement(parent.parent) || ts.isJsxFragment(parent.parent))
}

function isString(node) {
  return (
    ts.isStringLiteral(node) ||
    ts.isNoSubstitutionTemplateLiteral(node) ||
    ts.isTemplateHead(node) ||
    ts.isTemplateMiddle(node) ||
    ts.isTemplateTail(node)
  )
}

/** The selectors the brand stylesheet may hold, each once. */
const BRAND_BLOCKS = ['@theme inline', ':root', '.dark']

/**
 * Checks the brand stylesheet. It may only name the brand's colours: a theme
 * entry `--color-brand-x: var(--brand-x)` for each, a light value under
 * `:root` and a dark value under `.dark`, every value a colour literal. Any
 * other rule, selector or declaration is a way around the design system.
 */
export function checkBrandTokens(name, css) {
  const hits = []
  const at = (message) => hits.push(`${name}  ${message}`)
  const body = css.replace(/\/\*[\s\S]*?\*\//g, '')
  const blocks = new Map()
  const rest = body.replace(/([^{};]*)\{([^{}]*)\}/g, (_, selector, inner) => {
    const key = selector.trim()
    if (!BRAND_BLOCKS.includes(key)) at(`block ${key} is not allowed, only ${BRAND_BLOCKS.join(', ')}`)
    else if (blocks.has(key)) at(`block ${key} appears twice`)
    else blocks.set(key, inner)
    return ''
  })
  if (rest.trim() !== '') at(`text outside the blocks: ${rest.trim().split('\n')[0]}`)

  const names = {}
  for (const key of BRAND_BLOCKS) {
    names[key] = new Set()
    if (!blocks.has(key)) {
      at(`block ${key} is missing`)
      continue
    }
    for (const decl of blocks.get(key).split(';').map((d) => d.trim()).filter(Boolean)) {
      const colon = decl.indexOf(':')
      const prop = decl.slice(0, colon).trim()
      const value = decl.slice(colon + 1).trim()
      const brand = key === '@theme inline' ? /^--color-brand-([a-z]+)$/.exec(prop) : /^--brand-([a-z]+)$/.exec(prop)
      if (colon < 0 || !brand) {
        at(`${key} may not declare ${decl}`)
        continue
      }
      const ok = key === '@theme inline' ? value === `var(--brand-${brand[1]})` : colourLiteral.test(value)
      if (!ok) at(`${prop} in ${key} has the value ${value}`)
      names[key].add(brand[1])
    }
  }
  for (const key of BRAND_BLOCKS.slice(1)) {
    for (const colour of names['@theme inline']) if (!names[key].has(colour)) at(`brand-${colour} has no value under ${key}`)
    for (const colour of names[key]) if (!names['@theme inline'].has(colour)) at(`brand-${colour} under ${key} is not a theme colour`)
  }
  return hits
}

/**
 * Checks one source file. `name` is the path shown in messages; `entry` is
 * true for the one file allowed to import the stylesheet.
 */
/** The entry alone loads the token layer and the font faces. */
const entryStyles = /^(\.\/index\.css|@fontsource\/[a-z-]+\/\d{3}\.css)$/

/**
 * Layouts that only one component may draw, because a hand-drawn copy loses
 * what that component lines up: the controls of fields side by side, or the
 * values of facts in columns.
 */
const ownedLayouts = [
  { tag: 'Form.Row', owner: 'src/components/FieldRow.tsx', message: 'Form.Row used directly, use FieldRow so the controls line up' },
  { tag: 'dl', owner: 'src/components/FactList.tsx', message: 'definition list built by hand, use FactList so the values line up' },
]

/**
 * Form controls that fill whatever holds them unless told otherwise. Each one
 * takes its width from src/lib/widths.ts, so a priority is not drawn as wide
 * as a URL.
 */
const sizedControls = new Set(['Combobox', 'Input', 'NumberInput', 'Select', 'TextArea'])

/** Whether a className attribute names a width from src/lib/widths.ts. */
function namesWidth(attribute, sf) {
  const value = attribute?.initializer
  if (!value || !ts.isJsxExpression(value) || !value.expression) return false
  return /\bwidth\.(digits|number|name|full)\b/.test(value.expression.getText(sf))
}

export function checkSource(name, source, rules, { entry = false } = {}) {
  const hits = []
  const at = (line, message) => hits.push(`${name}:${line}  ${message}`)
  const lines = source.split('\n').length
  if (lines > MAX_LINES) at(1, `file has ${lines} lines, the limit is ${MAX_LINES}`)

  const kind = name.endsWith('.tsx') ? ts.ScriptKind.TSX : ts.ScriptKind.TS
  const sf = ts.createSourceFile(name, source, ts.ScriptTarget.Latest, true, kind)
  const lineOf = (node) => sf.getLineAndCharacterOfPosition(node.getStart(sf)).line + 1

  for (const range of [...source.matchAll(/\/\/[^\n]*|\/\*[\s\S]*?\*\//g)]) {
    if (silenced.test(range[0])) at(source.slice(0, range.index).split('\n').length, `silenced check or open marker: ${range[0].trim()}`)
  }

  const lucide = new Set()
  const visit = (node) => {
    for (const h of checkYadsNode(node, name)) at(lineOf(node), h)
    if (ts.isImportDeclaration(node) && ts.isStringLiteral(node.moduleSpecifier)) {
      const from = node.moduleSpecifier.text
      if (from.endsWith('.css') && !(entry && entryStyles.test(from))) at(lineOf(node), `stylesheet import ${from}`)
      if (from === 'lucide-react') {
        const named = node.importClause?.namedBindings
        if (named && ts.isNamedImports(named)) for (const el of named.elements) lucide.add(el.name.text)
      }
    }
    if (ts.isJsxAttribute(node) && node.name.getText(sf) === 'style') at(lineOf(node), 'inline style attribute')
    if ((ts.isJsxOpeningElement(node) || ts.isJsxSelfClosingElement(node)) && lucide.has(node.tagName.getText(sf))) {
      at(lineOf(node), `icon ${node.tagName.getText(sf)} rendered directly, pass it to a design system component`)
    }
    if (ts.isJsxOpeningElement(node) || ts.isJsxSelfClosingElement(node)) {
      const tag = node.tagName.getText(sf)
      for (const layout of ownedLayouts) if (tag === layout.tag && name !== layout.owner) at(lineOf(node), layout.message)
      if (sizedControls.has(tag)) {
        const className = node.attributes.properties.find(
          (prop) => ts.isJsxAttribute(prop) && prop.name.getText(sf) === 'className',
        )
        if (!namesWidth(className, sf)) at(lineOf(node), `${tag} without a width, give it className={width.…} from lib/widths`)
      }
    }
    if (ts.isCallExpression(node)) {
      const callee = node.expression.getText(sf)
      if (bannedCalls.has(callee) || bannedCalls.has(callee.replace(/^window\./, ''))) at(lineOf(node), `timer ${callee}`)
      if (/^console\./.test(callee)) at(lineOf(node), `console output ${callee}`)
    }
    if (isString(node) && !isRenderedText(node)) {
      for (const h of checkString(node.text, rules, { classes: inClassName(node) })) at(lineOf(node), h)
    }
    ts.forEachChild(node, visit)
  }
  visit(sf)
  return hits
}
