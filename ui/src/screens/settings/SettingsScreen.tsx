import { useQuery } from '@tanstack/react-query'
import { Info } from 'lucide-react'

import { datasourceApi } from '@/api/datasource'
import { keys } from '@/api/keys'
import { systemApi } from '@/api/system'
import { QueryState } from '@/components/QueryState'
import { Screen } from '@/components/Screen'
import { ContentBlock } from '@/design-system/components/ContentBlock'
import { Text } from '@/design-system/components/Text'
import { formatDate } from '@/lib/dates'

import { DataSourceBlock } from './DataSourceBlock'
import { PluginPathBlock } from './PluginPathBlock'

function About() {
  const version = useQuery({ queryKey: keys.system.version, queryFn: systemApi.version })
  return (
    <ContentBlock headingLevel={2}>
      <ContentBlock.Header icon={Info}>About</ContentBlock.Header>
      <ContentBlock.Content>
        <QueryState query={version} label="the version" rows={1}>
          {(data) => (
            <dl className="grid grid-cols-1 gap-3 sm:grid-cols-3">
              {[
                ['Version', data.version],
                ['Commit', data.commit],
                ['Built', formatDate(data.built_at)],
              ].map(([term, value]) => (
                <div key={term} className="flex flex-col gap-1">
                  <Text render={<dt />} size="sm" color="subtle">
                    {term}
                  </Text>
                  <Text render={<dd />} mono>
                    {value}
                  </Text>
                </div>
              ))}
            </dl>
          )}
        </QueryState>
      </ContentBlock.Content>
    </ContentBlock>
  )
}

/** Where Middleware Manager reads routers from, where it writes plugins, and which build is running. */
export function SettingsScreen() {
  const sources = useQuery({ queryKey: keys.datasource.all, queryFn: datasourceApi.list })
  return (
    <Screen title="Settings">
      <QueryState query={sources} label="the data sources" rows={4}>
        {(data) =>
          Object.entries(data.sources)
            .toSorted(([a], [b]) => a.localeCompare(b))
            .map(([name, source]) => (
              <DataSourceBlock key={name} name={name} source={source} active={name === data.active_source} />
            ))
        }
      </QueryState>
      <PluginPathBlock />
      <About />
    </Screen>
  )
}
