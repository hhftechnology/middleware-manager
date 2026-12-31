import type { ReactNode } from 'react'

import { Divider } from '@/design-system/components/Divider'
import { Text } from '@/design-system/components/Text'

/**
 * The last row of a block, for a change that cannot be undone, such as
 * deleting a certificate authority. A line sets it apart from the block's
 * other actions, and a sentence says what is lost before the button does it.
 */
export function DangerRow({ title, description, action }: { title: string; description: ReactNode; action: ReactNode }) {
  return (
    <>
      <Divider />
      <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div className="flex min-w-0 flex-col gap-1">
          <Text weight="semibold">{title}</Text>
          <Text size="sm" color="subtle">
            {description}
          </Text>
        </div>
        <div className="flex shrink-0">{action}</div>
      </div>
    </>
  )
}
