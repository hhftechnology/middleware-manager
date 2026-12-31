import type { ReactNode } from 'react'
import { useNavigate } from 'react-router'

import { Select } from '@/design-system/components/Select'
import { Tabs } from '@/design-system/components/Tabs'
import { readTab, type TabName } from '@/lib/tabs'
import { width } from '@/lib/widths'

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
  /** Set when a phone cannot fit the tabs side by side. They are a Select there: Yads never lets a strip scroll. */
  crowded?: boolean
}

/** Tabs whose choice lives in the address. Only the open tab is drawn, so the others load nothing. */
export function RoutedTabs<T extends string>({ label, tabs, current, pathFor, crowded = false }: RoutedTabsProps<T>) {
  const navigate = useNavigate()
  const go = (value: unknown) => void navigate(pathFor(readTab(tabs, String(value))))
  return (
    <Tabs value={current} onValueChange={go}>
      {crowded ? (
        <div className="md:hidden">
          <Select className={width.full} aria-label={label} value={current} onValueChange={go}>
            {tabs.map((tab) => (
              <Select.Item key={tab.value} value={tab.value}>
                {tab.label}
              </Select.Item>
            ))}
          </Select>
        </div>
      ) : null}
      <Tabs.List aria-label={label} className={crowded ? 'max-md:hidden' : undefined}>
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
