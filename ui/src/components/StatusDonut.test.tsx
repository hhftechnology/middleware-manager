import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'

import { arcs, describeStatus, StatusDonut, successes, successShare } from './StatusDonut'

describe('arcs', () => {
  it.each([
    ['nothing at all', { total: 0, warnings: 0, errors: 0 }, []],
    ['all fine, one ring with no gap', { total: 4, warnings: 0, errors: 0 }, [{ status: 'success', start: 0, length: 100 }]],
    [
      'a share each, a gap after each',
      { total: 4, warnings: 1, errors: 1 },
      [
        { status: 'success', start: 0, length: 49 },
        { status: 'warnings', start: 50, length: 24 },
        { status: 'errors', start: 75, length: 24 },
      ],
    ],
    ['only errors', { total: 2, warnings: 0, errors: 2 }, [{ status: 'errors', start: 0, length: 100 }]],
    [
      'more problems than the total, as a stale count can say',
      { total: 1, warnings: 1, errors: 1 },
      [
        { status: 'warnings', start: 0, length: 49 },
        { status: 'errors', start: 50, length: 49 },
      ],
    ],
  ])('%s', (_name, counts, want) => {
    expect(arcs(counts)).toEqual(want)
  })
})

describe('successes', () => {
  it.each([
    [{ total: 5, warnings: 1, errors: 2 }, 2],
    [{ total: 1, warnings: 1, errors: 1 }, 0],
  ])('%j has %i fine', (counts, want) => {
    expect(successes(counts)).toBe(want)
  })
})

describe('successShare', () => {
  it.each([
    [{ total: 0, warnings: 0, errors: 0 }, '–'],
    [{ total: 4, warnings: 1, errors: 0 }, '75%'],
    [{ total: 3, warnings: 0, errors: 1 }, '67%'],
  ])('%j is %s', (counts, want) => {
    expect(successShare(counts)).toBe(want)
  })
})

describe('describeStatus', () => {
  it.each([
    [{ total: 3, warnings: 1, errors: 1 }, 'TCP routers: 3 in all, 1 fine, 1 with a warning, 1 with an error'],
    [{ total: 5, warnings: 2, errors: 0 }, 'TCP routers: 5 in all, 3 fine, 2 with warnings, 0 with errors'],
  ])('%j', (counts, want) => {
    expect(describeStatus('TCP routers', counts)).toBe(want)
  })
})

describe('StatusDonut', () => {
  it('draws a quiet ring and one arc per status present, named in words', () => {
    const { container } = render(<StatusDonut noun="HTTP services" counts={{ total: 3, warnings: 0, errors: 1 }} />)
    expect(
      screen.getByRole('img', { name: 'HTTP services: 3 in all, 2 fine, 0 with warnings, 1 with an error' }),
    ).toBeInTheDocument()
    const drawn = [...container.querySelectorAll('circle[data-status]')].map((arc) => arc.getAttribute('data-status'))
    expect(drawn).toEqual(['success', 'errors'])
    expect(container.querySelectorAll('circle')).toHaveLength(3)
  })
})
