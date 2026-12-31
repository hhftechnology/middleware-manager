import { useEffect, type ReactNode } from 'react'

import { AppShell } from '@/design-system/components/AppShell'
import { Heading } from '@/design-system/components/Text'
import { TopBar } from '@/design-system/components/TopBar'
import { cn } from '@/design-system/lib/cn'
import { PRODUCT_NAME } from '@/lib/project'
import { READING_COLUMN } from '@/lib/widths'

export interface ScreenProps {
  /** The page's name: the tab's title, and the heading unless a trail takes its place. */
  title: string
  /** A breadcrumb trail, for a page inside another. Its last crumb is the page. */
  trail?: ReactNode
  actions?: ReactNode
  /**
   * `full` for lists, tables and the dashboard, which use the page's width.
   * `column` for a page read from top to bottom, such as a form or a detail
   * page, which keeps to a column of about 700 pixels.
   */
  layout?: 'full' | 'column'
  children: ReactNode
}

/** One screen in the shell's page: its top bar, then the scrolling content. */
export function Screen({ title, trail, actions, layout = 'full', children }: ScreenProps) {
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
        {layout === 'column' ? <div className={cn(READING_COLUMN, 'flex flex-col gap-4')}>{children}</div> : children}
      </AppShell.Content>
    </>
  )
}
