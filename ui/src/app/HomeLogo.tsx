import { Link as RouterLink } from 'react-router'

import { BrandMark } from '@/components/BrandMark'
import { Text } from '@/design-system/components/Text'
import { cn } from '@/design-system/lib/cn'
import { focusRing } from '@/design-system/lib/focus'

import { PRODUCT_NAME } from '@/lib/project'

/** The mark as the way home, filling the 40px box the rail and the phone bar give a logo. */
export function HomeLogo() {
  return (
    <RouterLink
      to="/"
      aria-label={`${PRODUCT_NAME} dashboard`}
      className={cn('flex size-10 items-center justify-center rounded-container-outer', focusRing)}
    >
      <BrandMark className="w-10" />
    </RouterLink>
  )
}

/**
 * The product's name under the mark while the rail is open. It truncates, so
 * it never spills while the rail animates between widths.
 */
export function BrandName() {
  return (
    <Text weight="semibold" color="inherit" className="truncate px-2 text-brand-navy">
      {PRODUCT_NAME}
    </Text>
  )
}
