import type { ReactNode } from 'react'
import { Link as RouterLink, useLinkClickHandler } from 'react-router'

import { Breadcrumbs } from '@/design-system/components/Breadcrumbs'
import { Link, type LinkSize } from '@/design-system/components/Link'

/** A crumb that moves within the app instead of reloading the page. */
export function Crumb({ to, children }: { to?: string; children: ReactNode }) {
  const onClick = useLinkClickHandler<HTMLAnchorElement>(to ?? '.')
  if (to === undefined) return <Breadcrumbs.Item>{children}</Breadcrumbs.Item>
  return (
    <Breadcrumbs.Item href={to} onClick={onClick}>
      {children}
    </Breadcrumbs.Item>
  )
}

/** The design system's text link, moving within the app. */
export function AppLink({ to, size, children }: { to: string; size?: LinkSize; children: ReactNode }) {
  return (
    <Link href={to} size={size} render={<RouterLink to={to} />}>
      {children}
    </Link>
  )
}
