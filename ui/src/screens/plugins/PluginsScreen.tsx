import { useParams } from 'react-router'

import { RoutedTabs } from '@/components/RoutedTabs'
import { Screen } from '@/components/Screen'
import { readTab, type TabName } from '@/lib/tabs'

import { InstalledPlugins } from './InstalledPlugins'
import { PluginCatalogue } from './PluginCatalogue'

const PLUGIN_TABS = [
  { value: 'installed', label: 'Installed' },
  { value: 'catalogue', label: 'Catalogue' },
] as const satisfies readonly TabName[]

/** Traefik plugins: the ones in Traefik's static configuration, and the public catalogue to add more from. */
export function PluginsScreen() {
  const { tab } = useParams()
  return (
    <Screen title="Plugins">
      <RoutedTabs
        label="Plugins"
        tabs={[
          { ...PLUGIN_TABS[0], content: <InstalledPlugins /> },
          { ...PLUGIN_TABS[1], content: <PluginCatalogue /> },
        ]}
        current={readTab(PLUGIN_TABS, tab)}
        pathFor={(next) => `/plugins/${next}`}
      />
    </Screen>
  )
}
