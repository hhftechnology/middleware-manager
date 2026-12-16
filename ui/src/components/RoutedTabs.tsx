import type { ReactNode } from 'react'
import { useNavigate } from 'react-router'

import { Tabs } from '@/design-system/components/Tabs'
import { readTab, type TabName } from '@/lib/tabs'

export interface RoutedTab<T extends string> extends TabName<T> {
  content: ReactNode
}

export interface RoutedTabsProps<T extends string> {
  /** Names the tab list for screen readers. */
  label: string
  tabs: readonly RoutedTab<T>[]
  current: T
  /** The address of each tab, so every tab can be linked to and the back button works. */
  pathFor: (tab: T) => string
}

/** Tabs whose choice lives in the address. Only the open tab is drawn, so the others load nothing. */
export function RoutedTabs<T extends string>({ label, tabs, current, pathFor }: RoutedTabsProps<T>) {
  const navigate = useNavigate()
  return (
    <Tabs value={current} onValueChange={(value) => void navigate(pathFor(readTab(tabs, String(value))))}>
      <Tabs.List aria-label={label}>
        {tabs.map((tab) => (
          <Tabs.Tab key={tab.value} value={tab.value}>
            {tab.label}
          </Tabs.Tab>
        ))}
      </Tabs.List>
      {tabs.map((tab) => (
        <Tabs.Panel key={tab.value} value={tab.value}>
          {tab.content}
        </Tabs.Panel>
      ))}
    </Tabs>
  )
}
