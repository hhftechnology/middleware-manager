import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'

import { checkBrandTokens, checkSource, checkString, colourRules, MAX_LINES } from './ui-rules.mjs'

const rules = colourRules(readFileSync(new URL('../src/design-system/styles/theme.css', import.meta.url), 'utf8'))
const tsx = (body) => checkSource('x.tsx', body, rules)

test('class strings', async (t) => {
  const cases = [
    ['semantic tokens pass', 'flex gap-4 bg-surface text-subtle', []],
    ['primitive utility', 'bg-stone-100', ['primitive utility bg-stone-100']],
    ['white is primitive', 'text-white', ['primitive utility text-white']],
    ['one-off size', 'w-[37px] flex', ['one-off value w-[37px]']],
    ['one-off variant', 'data-[state=open]:flex', ['one-off value data-[state=open]:flex']],
    ['css variable value', 'w-(--my-width) flex', ['one-off value w-(--my-width)']],
    ['important prefix', '!mt-2 flex', ['important override !mt-2']],
    ['important suffix', 'mt-2! flex', ['important override mt-2!']],
    ['any dark variant', 'dark:hidden flex', ['dark: override dark:hidden']],
    ['literal colour', '#ff0000', ['literal colour #ff0000']],
    ['primitive variable', 'var(--color-stone-500)', ['primitive colour variable --color-stone-500']],
    ['neutral tier variable', 'var(--neutral-3)', ['neutral tier variable --neutral-3']],
    ['prose is not classes', 'Saved! Could not reach the server.', []],
    ['json array is not classes', '[]', []],
  ]
  for (const [name, input, want] of cases) {
    await t.test(name, () => assert.deepEqual(checkString(input, rules), want))
  }
})

test('undefined font weight', () => {
  const thin = colourRules('--font-weight-normal: 400;')
  assert.deepEqual(checkString('font-medium flex-1', thin), ['undefined font weight font-medium'])
})

test('source structure', async (t) => {
  const cases = [
    ['inline style', 'export const A = () => <div style={{ color: "x" }} />', ['x.tsx:1  inline style attribute']],
    ['stylesheet import', "import './extra.css'\nexport {}", ['x.tsx:1  stylesheet import ./extra.css']],
    [
      'icon rendered directly',
      "import { Trash } from 'lucide-react'\nexport const A = () => <Trash />",
      ['x.tsx:2  icon Trash rendered directly, pass it to a design system component'],
    ],
    ['icon passed as prop', "import { Trash } from 'lucide-react'\nexport const A = () => <B startIcon={Trash} />", []],
    ['timer', 'setTimeout(() => {}, 5)', ['x.tsx:1  timer setTimeout']],
    ['window timer', 'window.setInterval(() => {}, 5)', ['x.tsx:1  timer window.setInterval']],
    ['console', 'console.log(1)', ['x.tsx:1  console output console.log']],
    ['silenced lint', '// oxlint-disable-next-line\nexport {}', ['x.tsx:1  silenced check or open marker: // oxlint-disable-next-line']],
    ['open marker', '/* TODO later */\nexport {}', ['x.tsx:1  silenced check or open marker: /* TODO later */']],
    ['class in attribute', 'export const A = () => <div className="text-red-500" />', ['x.tsx:1  primitive utility text-red-500']],
    ['rendered text ignored', 'export const A = () => <p>{"text-red-500"}</p>', []],
    ['comment ignored', '// bg-stone-100 is banned\nexport {}', []],
    ['fields side by side by hand', 'export const A = () => <Form.Row><b /></Form.Row>', ['x.tsx:1  Form.Row used directly, use FieldRow so the controls line up']],
    ['control without a width', 'export const A = () => <Select value={x} />', ['x.tsx:1  Select without a width, give it className={width.…} from lib/widths']],
    ['control with a class but no width', 'export const A = () => <Input className="font-mono" />', ['x.tsx:1  Input without a width, give it className={width.…} from lib/widths']],
    ['control with a width', 'export const A = () => <NumberInput className={width.number} />', []],
    ['control with a width and more', 'export const A = () => <TextArea className={cn(width.full, "font-mono")} />', []],
    ['facts listed by hand', 'export const A = () => <dl><dt /></dl>', ['x.tsx:1  definition list built by hand, use FactList so the values line up']],
  ]
  for (const [name, input, want] of cases) {
    await t.test(name, () => assert.deepEqual(tsx(input), want))
  }
})

test('the entry may import the stylesheet once', () => {
  const src = "import './index.css'\nexport {}"
  assert.deepEqual(checkSource('main.tsx', src, rules, { entry: true }), [])
  assert.deepEqual(checkSource('main.tsx', src, rules), ['main.tsx:1  stylesheet import ./index.css'])
})

test('the entry may load font faces, nothing else may', () => {
  const src = "import '@fontsource/inter/600.css'\nexport {}"
  assert.deepEqual(checkSource('main.tsx', src, rules, { entry: true }), [])
  assert.deepEqual(checkSource('x.tsx', src, rules), ['x.tsx:1  stylesheet import @fontsource/inter/600.css'])
  const other = "import 'some-lib/dist/styles.css'\nexport {}"
  assert.deepEqual(checkSource('main.tsx', other, rules, { entry: true }), ['main.tsx:1  stylesheet import some-lib/dist/styles.css'])
})

test('the two layout components may draw what they replace', () => {
  assert.deepEqual(checkSource('src/components/FieldRow.tsx', 'export const A = () => <Form.Row />', rules), [])
  assert.deepEqual(checkSource('src/components/FactList.tsx', 'export const A = () => <dl />', rules), [])
})

test('file length limit', () => {
  const long = 'export {}\n'.repeat(MAX_LINES)
  assert.deepEqual(checkSource('x.ts', long, rules), [`x.ts:1  file has ${MAX_LINES + 1} lines, the limit is ${MAX_LINES}`])
  assert.deepEqual(checkSource('x.ts', 'export {}\n'.repeat(MAX_LINES - 1), rules), [])
})

test('the brand stylesheet holds colour tokens only', async (t) => {
  const theme = '@theme inline { --color-brand-red: var(--brand-red); }'
  const light = ':root { --brand-red: #d41813; }'
  const dark = '.dark { --brand-red: #f25c55; }'
  const brand = (...blocks) => checkBrandTokens('brand.css', blocks.join('\n'))
  const cases = [
    ['the shipped file passes', [readFileSync(new URL('../src/brand.css', import.meta.url), 'utf8')], []],
    ['tokens with comments pass', ['/* note */', theme, light, dark], []],
    ['a rule for an element', [theme, light, dark, 'body { color: red; }'], ['brand.css  block body is not allowed, only @theme inline, :root, .dark']],
    ['a block twice', [theme, light, light, dark], ['brand.css  block :root appears twice']],
    ['a missing dark block', [theme, light], ['brand.css  block .dark is missing', 'brand.css  brand-red has no value under .dark']],
    ['a colour with no dark value', [theme, light, '.dark { }'], ['brand.css  brand-red has no value under .dark']],
    ['a value that is not a colour', [theme, ':root { --brand-red: var(--danger); }', dark], ['brand.css  --brand-red in :root has the value var(--danger)']],
    ['a theme entry for another name', ['@theme inline { --color-brand-red: var(--brand-navy); }', light, dark], ['brand.css  --color-brand-red in @theme inline has the value var(--brand-navy)']],
    ['a token outside the brand', [theme, ':root { --brand-red: #d41813; --surface: #fff; }', dark], ['brand.css  :root may not declare --surface: #fff']],
    ['a property, not a token', [theme, light, '.dark { --brand-red: #f25c55; color: red; }'], ['brand.css  .dark may not declare color: red']],
    ['a colour only in light', [theme, ':root { --brand-red: #d41813; --brand-navy: #1c4475; }', dark], ['brand.css  brand-navy under :root is not a theme colour']],
    ['an at-rule outside the blocks', ['@import "x.css";', theme, light, dark], ['brand.css  text outside the blocks: @import "x.css";']],
  ]
  for (const [name, input, want] of cases) {
    await t.test(name, () => assert.deepEqual(brand(...input), want))
  }
})

// https://yet-ds.com: the parts of its guide a source file can show.
test('Yads in class strings', async (t) => {
  const cases = [
    ['a fixed corner', 'rounded-lg border-surface-border', ['fixed corner rounded-lg, use a Yads role such as rounded-container-inner']],
    ['a fixed corner on one side', 'flex rounded-t-md', ['fixed corner rounded-t-md, use a Yads role such as rounded-container-inner']],
    ['a corner role', 'flex rounded-container-outer', []],
    ['a pill', 'size-4 rounded-full', []],
    ['a literal duration', 'transition-colors duration-200', ['one-off motion duration-200, use a Yads motion token']],
    ['another easing', 'transition-colors ease-in-out', ['one-off motion ease-in-out, use a Yads motion token']],
    ['a Tailwind animation', 'size-4 animate-spin', ['one-off motion animate-spin, use a Yads motion token']],
    ['the Yads motion tokens', 'transition-colors duration-fast ease-standard animate-fade-in', []],
    ['uppercase text', 'text-sm uppercase', ['type styling uppercase, Yads sets text in sentence case at its own spacing']],
    ['custom tracking', 'text-sm tracking-wide', ['type styling tracking-wide, Yads sets text in sentence case at its own spacing']],
    ['a gradient', 'flex bg-linear-to-r', ['gradient bg-linear-to-r']],
  ]
  for (const [name, input, want] of cases) {
    await t.test(name, () => assert.deepEqual(checkString(input, rules), want))
  }
})

test('Yads in source', async (t) => {
  const cases = [
    ['a lone class word', 'export const A = () => <div className="uppercase" />', ['x.tsx:1  type styling uppercase, Yads sets text in sentence case at its own spacing']],
    ['the same word as content', 'export const A = () => <B kind="uppercase" />', []],
    ['a raw button', 'export const A = () => <button>Save</button>', ['x.tsx:1  raw <button>, use Button']],
    ['a raw link', 'export const A = () => <a href="/">Home</a>', ['x.tsx:1  raw <a>, use Link or AppLink']],
    ['a raw input', 'export const A = () => <input />', ['x.tsx:1  raw <input>, use Input, Checkbox or Switch']],
    ['a raw table', 'export const A = () => <table />', ['x.tsx:1  raw <table>, use Table']],
    ['raw code', 'export const A = () => <code>x</code>', ['x.tsx:1  raw <code>, use Code']],
    ['a raw heading', 'export const A = () => <h2>x</h2>', ['x.tsx:1  raw <h2>, use Heading']],
    ['a drawn icon', 'export const A = () => <svg />', ['x.tsx:1  raw <svg>, use Icon']],
    ['a list and layout', 'export const A = () => <ul><li><div /></li></ul>', []],
    ['another UI library', "import { Dialog } from '@base-ui/react/dialog'\nexport {}", ["x.tsx:1  UI library @base-ui/react/dialog, use the Yads component"]],
    ['another toast', "import { toast } from 'sonner'\nexport {}", ['x.tsx:1  UI library sonner, use the Yads component']],
    ['please', 'export const A = () => <B>Please wait</B>', ['x.tsx:1  wording "please" in: Please wait']],
    ['successfully', "export const a = 'Rule saved successfully'", ['x.tsx:1  wording "successfully" in: Rule saved successfully']],
    ['an exclamation mark', "export const a = 'Rule saved!'", ['x.tsx:1  wording "!" in: Rule saved!']],
    ['OK as an action', 'export const A = () => <Button>OK</Button>', ['x.tsx:1  "OK" as an answer, name the action']],
    ['Yes as an action', 'export const A = () => <B action="Yes" />', ['x.tsx:1  "Yes" as an answer, name the action']],
    ['No at the start of a sentence', 'export const a = `No  match.`; export const A = () => <B>No {x} yet.</B>', []],
    ['plain wording', 'export const A = () => <Button>Delete rule</Button>', []],
    ['a button that moves', "export const A = () => <Button onClick={() => navigate('/x')}>Open</Button>", ['x.tsx:1  navigation from onClick, render a link so it opens in a new tab too']],
    ['moving on once saved', "export const A = () => <Button onClick={() => save(x, { onSuccess: () => navigate('/x') })}>Save</Button>", []],
  ]
  for (const [name, source, want] of cases) {
    await t.test(name, () => assert.deepEqual(tsx(source), want))
  }
  await t.test('the brand mark may draw itself', () => {
    assert.deepEqual(checkSource('src/components/BrandMark.tsx', 'export const A = () => <svg />', rules), [])
  })
})
