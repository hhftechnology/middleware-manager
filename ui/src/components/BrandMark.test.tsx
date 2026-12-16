import { render } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { BrandMark } from './BrandMark'
import { MARK_PATHS, MARK_VIEWBOX } from './brandMarkPaths'
import favicon from '../../public/favicon.svg?raw'
import logo from '../../public/logo.svg?raw'

function drawn(source: string) {
  const svg = new DOMParser().parseFromString(source, 'image/svg+xml')
  return {
    viewBox: svg.documentElement.getAttribute('viewBox'),
    paths: [...svg.querySelectorAll('path')].map((path) => ({
      tone: path.parentElement?.getAttribute('fill'),
      evenOdd: path.getAttribute('fill-rule') === 'evenodd',
      d: path.getAttribute('d'),
    })),
  }
}

const LIGHT = { red: '#d41813', navy: '#1c4475' }
const expected = MARK_PATHS.map((path) => ({ tone: LIGHT[path.tone], evenOdd: path.evenOdd, d: path.d }))

describe('BrandMark', () => {
  it('draws every path in its brand colour and hides from assistive tech', () => {
    const { container } = render(<BrandMark className="w-8" />)
    const svg = container.querySelector('svg')
    expect(svg).toHaveAttribute('aria-hidden', 'true')
    expect(svg).toHaveAttribute('viewBox', MARK_VIEWBOX)
    expect(svg).toHaveClass('w-8')
    const paths = [...container.querySelectorAll('path')]
    expect(paths.map((p) => p.getAttribute('class'))).toEqual(MARK_PATHS.map((p) => `fill-brand-${p.tone}`))
    expect(paths.filter((p) => p.getAttribute('fill-rule') === 'evenodd')).toHaveLength(
      MARK_PATHS.filter((p) => p.evenOdd).length,
    )
  })

  it.each([
    ['logo.svg', logo, MARK_VIEWBOX],
    ['favicon.svg', favicon, '1.5 -2 86 86'],
  ])('matches the paths in public/%s', (_name, source, viewBox) => {
    const svg = drawn(source)
    expect(svg.paths).toEqual(expected)
    expect(svg.viewBox).toBe(viewBox)
  })
})
