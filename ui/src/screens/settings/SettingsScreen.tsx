import { useQuery } from '@tanstack/react-query'
import { Info } from 'lucide-react'

import { datasourceApi } from '@/api/datasource'
import { keys } from '@/api/keys'
import { systemApi } from '@/api/system'
import { FactList } from '@/components/FactList'
import { QueryState } from '@/components/QueryState'
import { Screen } from '@/components/Screen'
import { ContentBlock } from '@/design-system/components/ContentBlock'
import { formatDate } from '@/lib/dates'

import { DataSourceBlock } from './DataSourceBlock'
import { PluginPathBlock } from './PluginPathBlock'
import { PluginUpdatesBlock } from './PluginUpdatesBlock'

function About() {
  const version = useQuery({ queryKey: keys.system.version, queryFn: systemApi.version })
  return (
    <ContentBlock headingLevel={2}>
      <ContentBlock.Header icon={Info}>About</ContentBlock.Header>
      <ContentBlock.Content>
        <QueryState query={version} label="the version" rows={1}>
          {(data) => (
            <FactList
              columns={3}
              facts={[
                { term: 'Version', value: data.version, mono: true },
                { term: 'Commit', value: data.commit, mono: true },
                { term: 'Built', value: formatDate(data.built_at), mono: true },
              ]}
            />
          )}
        </QueryState>
      </ContentBlock.Content>
    </ContentBlock>
  )
}

/** Where Middleware Manager reads routers from, plugin updates, where it writes plugins, and which build is running. */
export function SettingsScreen() {
  const sources = useQuery({ queryKey: keys.datasource.all, queryFn: datasourceApi.list })
  return (
    <Screen title="Settings" layout="column">
      <QueryState query={sources} label="the data sources" rows={4}>
        {(data) =>
          Object.entries(data.sources)
            .toSorted(([a], [b]) => a.localeCompare(b))
            .map(([name, source]) => (
              <DataSourceBlock
                key={name}
                name={name}
                source={source}
                active={name === data.active_source}
                providerTokenSet={data.provider_token_set}
              />
            ))
        }
      </QueryState>
      <PluginUpdatesBlock />
      <PluginPathBlock />
      <About />
    </Screen>
  )
}
