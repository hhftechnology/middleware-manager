import type { ReactNode } from 'react'
import { Plus } from 'lucide-react'
import { Link as RouterLink, useLinkClickHandler } from 'react-router'

import { Breadcrumbs } from '@/design-system/components/Breadcrumbs'
import { buttonStyles } from '@/design-system/components/Button'
import { Icon } from '@/design-system/components/Icon'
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

/**
 * A top bar's "New …" action: a link, because it moves to another page, drawn
 * as a secondary button with a plus, because it starts something.
 */
export function NewLink({ to, children }: { to: string; children: ReactNode }) {
  return (
    <RouterLink to={to} className={buttonStyles({ appearance: 'secondary', size: 'default' })}>
      <Icon icon={Plus} size="base" />
      {children}
    </RouterLink>
  )
}
