import { useEffect, type ReactNode } from 'react'

import { AppShell } from '@/design-system/components/AppShell'
import { Heading } from '@/design-system/components/Text'
import { TopBar } from '@/design-system/components/TopBar'
import { PRODUCT_NAME } from '@/lib/project'

export interface ScreenProps {
  /** The page's name: the tab's title, and the heading unless a trail takes its place. */
  title: string
  /** A breadcrumb trail, for a page inside another. Its last crumb is the page. */
  trail?: ReactNode
  actions?: ReactNode
  children: ReactNode
}

/** One screen in the shell's page: its top bar, then the scrolling content. */
export function Screen({ title, trail, actions, children }: ScreenProps) {
  useEffect(() => {
    document.title = `${title} · ${PRODUCT_NAME}`
  }, [title])

  return (
    <>
      <TopBar
        start={
          trail ?? (
            <Heading level={1} size="base" weight="bold">
              {title}
            </Heading>
          )
        }
        end={actions}
      />
      <AppShell.Content>
        {trail ? (
          <Heading level={1} size="xl" weight="bold">
            {title}
          </Heading>
        ) : null}
        {children}
      </AppShell.Content>
    </>
  )
}
