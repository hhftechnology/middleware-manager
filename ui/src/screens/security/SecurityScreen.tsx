import { useParams } from 'react-router'

import { RoutedTabs } from '@/components/RoutedTabs'
import { Screen } from '@/components/Screen'
import { readTab, type TabName } from '@/lib/tabs'

import { HeadersTab } from './HeadersTab'
import { MTLSTab } from './MTLSTab'
import { TlsTab } from './TlsTab'

const SECURITY_TABS = [
  { value: 'tls', label: 'TLS' },
  { value: 'headers', label: 'Secure headers' },
  { value: 'mtls', label: 'Mutual TLS' },
] as const satisfies readonly TabName[]

/** The security settings every resource shares; each resource turns them on for itself. */
export function SecurityScreen() {
  const { tab } = useParams()
  return (
    <Screen title="Security" layout="column">
      <RoutedTabs
        label="Security settings"
        tabs={[
          { ...SECURITY_TABS[0], content: <TlsTab /> },
          { ...SECURITY_TABS[1], content: <HeadersTab /> },
          { ...SECURITY_TABS[2], content: <MTLSTab /> },
        ]}
        current={readTab(SECURITY_TABS, tab)}
        pathFor={(next) => `/security/${next}`}
      />
    </Screen>
  )
}
