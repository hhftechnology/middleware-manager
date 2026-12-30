import type { ReactNode } from 'react'

import { Text } from '@/design-system/components/Text'

export interface Fact {
  term: string
  value: ReactNode
  /** Sets the value in the monospaced face, for names and versions. */
  mono?: boolean
}

const COLUMNS = {
  2: 'grid grid-cols-1 gap-3 sm:grid-cols-2',
  3: 'grid grid-cols-1 gap-3 sm:grid-cols-3',
  4: 'grid grid-cols-2 gap-3 sm:grid-cols-4',
} as const

/**
 * Read-only facts in columns, each a term over its value.
 *
 * Each term and value pair spans two rows of the list's grid and takes them
 * as a subgrid, so a term that wraps onto a second line moves every value in
 * its row down with it and the values stay on one line.
 */
export function FactList({ facts, columns }: { facts: Fact[]; columns: keyof typeof COLUMNS }) {
  return (
    <dl data-slot="fact-list" className={COLUMNS[columns]}>
      {facts.map((fact) => (
        <div key={fact.term} className="row-span-2 grid grid-rows-subgrid gap-1">
          <Text render={<dt />} size="sm" color="subtle">
            {fact.term}
          </Text>
          <Text render={<dd />} mono={fact.mono}>
            {fact.value}
          </Text>
        </div>
      ))}
    </dl>
  )
}
