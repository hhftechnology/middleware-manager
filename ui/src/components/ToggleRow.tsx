import type { ReactNode } from 'react'

import { Badge } from '@/design-system/components/Badge'
import { Button } from '@/design-system/components/Button'
import { Text } from '@/design-system/components/Text'

export interface ToggleRowProps {
  label: string
  description: ReactNode
  enabled: boolean
  /** Set while the change is on its way, so the row cannot be pressed twice. */
  pending: boolean
  onChange: (enabled: boolean) => void
  /** Why the row cannot be changed right now, shown in place of the button. */
  lockedReason?: string
}

/**
 * A setting the server keeps. Its state is a badge and the change is a
 * button, not a switch: a switch promises an instant change, and this one
 * goes to the server and can fail.
 */
export function ToggleRow({ label, description, enabled, pending, onChange, lockedReason }: ToggleRowProps) {
  return (
    <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
      <div className="flex min-w-0 flex-col gap-1">
        <div className="flex items-center gap-2">
          <Text weight="semibold">{label}</Text>
          <Badge color={enabled ? 'green' : 'neutral'}>{enabled ? 'On' : 'Off'}</Badge>
        </div>
        <Text size="sm" color="subtle">
          {description}
        </Text>
        {lockedReason ? (
          <Text size="sm" color="subtle">
            {lockedReason}
          </Text>
        ) : null}
      </div>
      {lockedReason ? null : (
        <Button
          appearance="secondary"
          disabled={pending}
          aria-label={`${enabled ? 'Turn off' : 'Turn on'} ${label}`}
          onClick={() => onChange(!enabled)}
        >
          {enabled ? 'Turn off' : 'Turn on'}
        </Button>
      )}
    </div>
  )
}
