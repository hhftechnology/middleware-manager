import { cn } from '@/design-system/lib/cn'

import { MARK_PATHS, MARK_VIEWBOX } from './brandMarkPaths'

const TONE = { red: 'fill-brand-red', navy: 'fill-brand-navy' } as const

/**
 * The middleware-manager mark, painted with the brand tokens so it takes the
 * lighter colours in dark mode. Decorative: whatever holds it names it.
 */
export function BrandMark({ className }: { className?: string }) {
  return (
    <svg viewBox={MARK_VIEWBOX} aria-hidden="true" focusable="false" className={cn('h-auto shrink-0', className)}>
      {MARK_PATHS.map((path) => (
        <path key={path.d} className={TONE[path.tone]} fillRule={path.evenOdd ? 'evenodd' : undefined} d={path.d} />
      ))}
    </svg>
  )
}
