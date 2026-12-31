// The parts of the Yads guide (https://yet-ds.com) a source file can show:
// corners by role, its own motion and type, its components instead of raw
// elements or another library's, its wording, and links for navigation.
import ts from 'typescript'

const corner = /^rounded(?:-(?:[trblse]|[trbl][trbl]|[se][se]))?(?:-(?:2xs|xs|sm|md|lg|xl|[234]xl))?$/
const motion = /^(?:duration-\d+|delay-\d+|ease-(?:in|out|in-out|linear|initial)|animate-(?:spin|ping|pulse|bounce))$/
const typeStyle = /^(?:uppercase|capitalize|tracking-.+)$/
const gradient = /^bg-(?:gradient|linear|radial|conic)(?:-|$)/

/** What one class name breaks. `bare` is the token without its variants. */
export function checkYadsClass(bare, token) {
  if (corner.test(bare)) return [`fixed corner ${token}, use a Yads role such as rounded-container-inner`]
  if (motion.test(bare)) return [`one-off motion ${token}, use a Yads motion token`]
  if (typeStyle.test(bare)) return [`type styling ${token}, Yads sets text in sentence case at its own spacing`]
  if (gradient.test(bare)) return [`gradient ${token}`]
  return []
}

/** Elements Yads has a component for. Lists and layout elements are not here. */
const RAW = new Map([
  ['a', 'Link or AppLink'],
  ['button', 'Button'],
  ['code', 'Code'],
  ['dialog', 'Dialog or AlertDialog'],
  ['hr', 'Divider'],
  ['input', 'Input, Checkbox or Switch'],
  ['kbd', 'Kbd'],
  ['label', 'Field'],
  ['progress', 'ProgressBar'],
  ['select', 'Select'],
  ['svg', 'Icon'],
  ['table', 'Table'],
  ['textarea', 'TextArea'],
  ...['h1', 'h2', 'h3', 'h4', 'h5', 'h6'].map((tag) => [tag, 'Heading']),
])

/** The product's own mark is the one drawing Yads cannot supply. */
const ALLOWED = new Set(['src/components/BrandMark.tsx svg'])

const library =
  /^(?:@base-ui|@radix-ui|@headlessui|@mui|@chakra-ui|@mantine|@ariakit)\/|^(?:radix-ui|antd|cmdk|sonner|vaul|react-hot-toast|class-variance-authority|clsx|tailwind-merge|tailwind-variants)(?:\/|$)/

const answers = /^\s*(OK|Ok|Okay|Yes|No)\s*$/

function checkWording(text, whole) {
  const hits = []
  const shown = text.trim().replace(/\s+/g, ' ')
  for (const word of ['please', 'successfully']) {
    if (new RegExp(`\\b${word}\\b`, 'i').test(shown)) hits.push(`wording "${word}" in: ${shown}`)
  }
  if (/\w!(?:\s|$)/.test(shown) && /\s/.test(shown)) hits.push(`wording "!" in: ${shown}`)
  const answer = whole && answers.exec(shown)
  if (answer) hits.push(`"${answer[1]}" as an answer, name the action`)
  return hits
}

/** Whether a call runs in an onClick handler itself, not in a later callback. */
function runsOnClick(node) {
  let n = node.parent
  while (n && !ts.isFunctionLike(n)) n = n.parent
  while (n && !ts.isJsxAttribute(n)) {
    n = n.parent
    if (n && (ts.isFunctionLike(n) || ts.isCallExpression(n))) return false
  }
  return !!n && n.name.getText() === 'onClick'
}

/** Whether a string is part of a className, where even one plain word is a class. */
export function inClassName(node) {
  let n = node.parent
  while (n && !ts.isJsxAttribute(n) && !ts.isJsxElement(n) && !ts.isFunctionLike(n)) n = n.parent
  return !!n && ts.isJsxAttribute(n) && n.name.getText() === 'className'
}

/** What one syntax node breaks. `name` is the file's path under ui/. */
export function checkYadsNode(node, name) {
  if (ts.isImportDeclaration(node) && library.test(node.moduleSpecifier.text)) {
    return [`UI library ${node.moduleSpecifier.text}, use the Yads component`]
  }
  if (ts.isJsxOpeningElement(node) || ts.isJsxSelfClosingElement(node)) {
    const tag = node.tagName.getText()
    if (RAW.has(tag) && !ALLOWED.has(`${name} ${tag}`)) return [`raw <${tag}>, use ${RAW.get(tag)}`]
  }
  if (ts.isCallExpression(node) && node.expression.getText() === 'navigate' && runsOnClick(node)) {
    return ['navigation from onClick, render a link so it opens in a new tab too']
  }
  if (ts.isJsxText(node) || ts.isStringLiteralLike(node) || ts.isTemplateHead(node) || ts.isTemplateMiddleOrTemplateTail(node)) {
    // Half a sentence, such as `No ${kind} match`, is not an answer.
    const whole = ts.isJsxText(node) ? node.parent.children.length === 1 : ts.isStringLiteralLike(node)
    return checkWording(node.text, whole)
  }
  return []
}
