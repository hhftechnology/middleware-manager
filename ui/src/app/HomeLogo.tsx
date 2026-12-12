import { SlidersHorizontal } from 'lucide-react'
import { Link as RouterLink } from 'react-router'

import { Icon } from '@/design-system/components/Icon'
import { cn } from '@/design-system/lib/cn'
import { focusRing } from '@/design-system/lib/focus'

/** The mark as the way home, filling the 40px box the rail and the phone bar give a logo. */
export function HomeLogo() {
  return (
    <RouterLink
      to="/"
      aria-label="middleware-manager dashboard"
      className={cn('flex size-10 items-center justify-center rounded-lg text-nav-content-primary', focusRing)}
    >
      <Icon icon={SlidersHorizontal} size="large" />
    </RouterLink>
  )
}
