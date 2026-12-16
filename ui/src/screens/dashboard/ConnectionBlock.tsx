import type { UseQueryResult } from '@tanstack/react-query'
import { Cable } from 'lucide-react'

import type { DataSources } from '@/api/datasource'
import { QueryState } from '@/components/QueryState'
import { AppLink } from '@/components/RouterLinks'
import { ContentBlock } from '@/design-system/components/ContentBlock'
import { Text } from '@/design-system/components/Text'
import { sourceLabel } from '@/lib/datasource'

/** Where Middleware Manager reads resources from, with a way to change it. */
export function ConnectionBlock({ sources }: { sources: UseQueryResult<DataSources> }) {
  return (
    <ContentBlock headingLevel={2}>
      <ContentBlock.Header icon={Cable} actions={<AppLink to="/settings">Change in Settings</AppLink>}>
        Data source
      </ContentBlock.Header>
      <ContentBlock.Content>
        <QueryState query={sources} label="the data source" rows={1}>
          {(data) => {
            const active = data.sources[data.active_source]
            return (
              <div className="flex flex-col gap-1">
                <Text weight="semibold">{sourceLabel(data.active_source)}</Text>
                {active ? (
                  <Text size="sm" color="subtle" mono>
                    {active.type} · {active.url}
                  </Text>
                ) : (
                  <Text size="sm" color="subtle">
                    The active source has no saved settings yet.
                  </Text>
                )}
              </div>
            )
          }}
        </QueryState>
      </ContentBlock.Content>
    </ContentBlock>
  )
}
