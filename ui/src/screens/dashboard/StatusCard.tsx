import { CircleCheck, CircleX, TriangleAlert, type LucideIcon } from 'lucide-react'

import { AppLink } from '@/components/RouterLinks'
import { StatusDonut, successes, type Status, type StatusCounts } from '@/components/StatusDonut'
import { Card } from '@/design-system/components/Card'
import { Icon } from '@/design-system/components/Icon'
import { Heading, Text } from '@/design-system/components/Text'

interface Line {
  status: Status
  label: string
  icon: LucideIcon
  colour: string
  value: (counts: StatusCounts) => number
}

const LINES: Line[] = [
  {
    status: 'success',
    label: 'Success',
    icon: CircleCheck,
    colour: 'text-feedback-success-highlight',
    value: successes,
  },
  {
    status: 'warnings',
    label: 'Warnings',
    icon: TriangleAlert,
    colour: 'text-feedback-warning-highlight',
    value: (counts) => counts.warnings,
  },
  {
    status: 'errors',
    label: 'Errors',
    icon: CircleX,
    colour: 'text-feedback-danger-highlight',
    value: (counts) => counts.errors,
  },
]

export interface StatusCardProps {
  /** What is counted, as a heading: "Routers". */
  title: string
  /** The same in a sentence: "HTTP routers". */
  noun: string
  counts: StatusCounts
  /** The live view that lists them. */
  to: string
}

/** One kind of Traefik object: a ring of how they stand, the numbers in words, and where to see them. */
export function StatusCard({ title, noun, counts, to }: StatusCardProps) {
  return (
    <Card>
      <div className="flex items-center justify-between gap-2">
        <Heading level={4} size="base">
          {title}
        </Heading>
        <AppLink to={to} size="sm">
          Explore
        </AppLink>
      </div>
      <div className="flex items-center gap-4">
        <StatusDonut noun={noun} counts={counts} />
        <ul aria-label={`${title} by status`} className="flex flex-col gap-1">
          {LINES.map((line) => (
            <li key={line.status} className="flex items-center gap-2">
              <Icon icon={line.icon} size="small" className={line.colour} />
              <Text size="sm" color="subtle" render={<span />}>
                {line.label}
              </Text>
              <Text size="sm" weight="semibold" render={<span />}>
                {line.value(counts)}
              </Text>
            </li>
          ))}
        </ul>
      </div>
    </Card>
  )
}
