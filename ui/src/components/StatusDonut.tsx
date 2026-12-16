import { Text } from '@/design-system/components/Text'
import { cn } from '@/design-system/lib/cn'

/** Counts as Traefik reports them for one kind of object. */
export interface StatusCounts {
  total: number
  warnings: number
  errors: number
}

export type Status = 'success' | 'warnings' | 'errors'

/** Each status, in the order Traefik's own dashboard draws them, with its stroke. */
export const STATUS_STROKE: Record<Status, string> = {
  success: 'stroke-feedback-success-highlight',
  warnings: 'stroke-feedback-warning-highlight',
  errors: 'stroke-feedback-danger-highlight',
}

/** How many are fine: the ones Traefik counted with no warning and no error. */
export function successes(counts: StatusCounts): number {
  return Math.max(0, counts.total - counts.warnings - counts.errors)
}

export interface Arc {
  status: Status
  /** Where the arc starts, as a share of the ring out of 100, from the top. */
  start: number
  /** How long the arc is, out of 100, after the gap that keeps it apart from its neighbour. */
  length: number
}

/** The ring's circumference in its own units, so a share of 100 is a length along it. */
const RING = 100
/** A thin gap between arcs, in ring units, so two colours never touch. */
const GAP = 1

/** The arcs to draw, one for each status that has any, in Traefik's order. */
export function arcs(counts: StatusCounts): Arc[] {
  const values: [Status, number][] = [
    ['success', successes(counts)],
    ['warnings', counts.warnings],
    ['errors', counts.errors],
  ]
  const sum = values.reduce((total, [, value]) => total + value, 0)
  const present = values.filter(([, value]) => value > 0)
  if (sum === 0) return []
  const gap = present.length > 1 ? GAP : 0
  let start = 0
  return present.map(([status, value]) => {
    const share = (value / sum) * RING
    const arc = { status, start, length: Math.max(share - gap, 0) }
    start += share
    return arc
  })
}

/** "75%", the share that is fine, or a dash when there is nothing to share out. */
export function successShare(counts: StatusCounts): string {
  const sum = successes(counts) + counts.warnings + counts.errors
  return sum === 0 ? '–' : `${Math.round((successes(counts) / sum) * 100)}%`
}

/** "HTTP routers: 4 in all, 3 fine, 1 with a warning, 0 with errors", for whoever cannot see the ring. */
export function describeStatus(noun: string, counts: StatusCounts): string {
  const fine = successes(counts)
  const warnings = counts.warnings === 1 ? '1 with a warning' : `${counts.warnings} with warnings`
  const errors = counts.errors === 1 ? '1 with an error' : `${counts.errors} with errors`
  return `${noun}: ${counts.total} in all, ${fine} fine, ${warnings}, ${errors}`
}

/**
 * A ring that shares itself out between what is fine, what has warnings and
 * what has errors, as Traefik's dashboard draws it. The numbers beside it say
 * the same thing in words, so the colours never carry it alone.
 */
export function StatusDonut({ noun, counts, className }: { noun: string; counts: StatusCounts; className?: string }) {
  return (
    <div className={cn('relative size-24 shrink-0', className)}>
      <svg viewBox="0 0 42 42" role="img" aria-label={describeStatus(noun, counts)} className="size-full">
        <circle cx="21" cy="21" r="16" pathLength={RING} fill="none" strokeWidth="5" className="stroke-surface-border" />
        {arcs(counts).map((arc) => (
          <circle
            key={arc.status}
            data-status={arc.status}
            cx="21"
            cy="21"
            r="16"
            pathLength={RING}
            fill="none"
            strokeWidth="5"
            strokeDasharray={`${arc.length} ${RING - arc.length}`}
            strokeDashoffset={-arc.start}
            transform="rotate(-90 21 21)"
            className={STATUS_STROKE[arc.status]}
          />
        ))}
      </svg>
      {/* The share is in the ring's name already, so a screen reader does not hear it twice. */}
      <Text
        size="sm"
        weight="semibold"
        aria-hidden
        className="absolute inset-0 flex items-center justify-center"
        render={<span />}
      >
        {successShare(counts)}
      </Text>
    </div>
  )
}
