import { useQuery } from '@tanstack/react-query'
import { CircleArrowUp } from 'lucide-react'

import { keys } from '@/api/keys'
import { pluginsApi, type PluginUpdate } from '@/api/plugins'
import { ChangeError } from '@/components/ChangeError'
import { QueryState } from '@/components/QueryState'
import { Badge } from '@/design-system/components/Badge'
import { Button } from '@/design-system/components/Button'
import { ContentBlock } from '@/design-system/components/ContentBlock'
import { Text } from '@/design-system/components/Text'

import { PluginLogo } from '../plugins/PluginLogo'
import { useChange } from '../shared/useChange'

function UpdateRow({ update }: { update: PluginUpdate }) {
  const apply = useChange(() => pluginsApi.install(update.moduleName, update.latestVersion), {
    invalidate: [keys.plugins.all],
    success: (_args, result) => result.message,
  })
  return (
    <li aria-label={update.name} className="flex flex-col gap-2">
      <ChangeError error={apply.error} />
      <div className="flex flex-wrap items-center gap-3">
        <PluginLogo name={update.displayName || update.name} catalogueId={update.catalogueId} hasIcon={update.hasIcon} />
        <div className="flex min-w-0 flex-1 flex-col">
          <Text weight="semibold">{update.displayName || update.name}</Text>
          <Text size="sm" color="subtle" mono className="truncate">
            {update.moduleName}
          </Text>
        </div>
        <Text size="sm" mono>
          {update.installedVersion} to {update.latestVersion}
        </Text>
        <Button
          appearance="secondary"
          size="small"
          disabled={apply.isPending}
          aria-label={`Update ${update.name} to ${update.latestVersion}`}
          onClick={() => apply.mutate(undefined)}
        >
          Update
        </Button>
      </div>
    </li>
  )
}

/**
 * Installed plugins the catalogue has a newer version of. Updating changes
 * the version in Traefik's static configuration; Traefik fetches it on its
 * next restart. Without the catalogue nothing can be compared, and the block
 * says so rather than claiming every plugin is current.
 */
export function PluginUpdatesBlock() {
  const updates = useQuery({ queryKey: keys.plugins.updates, queryFn: pluginsApi.updates })
  const count = updates.data?.updates.length ?? 0
  return (
    <ContentBlock headingLevel={2}>
      <ContentBlock.Header icon={CircleArrowUp}>
        <span className="flex items-center gap-2">
          Plugin updates
          {count > 0 ? <Badge color="amber">{count === 1 ? '1 available' : `${count} available`}</Badge> : null}
        </span>
      </ContentBlock.Header>
      <ContentBlock.Content>
        <QueryState query={updates} label="plugin updates" rows={2}>
          {(data) => {
            if (!data.checked) {
              return (
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <Text color="subtle">
                    The plugin catalogue is out of reach, so updates could not be checked. Installed plugins keep
                    working.
                  </Text>
                  <Button appearance="secondary" size="small" onClick={() => void updates.refetch()}>
                    Check again
                  </Button>
                </div>
              )
            }
            if (data.updates.length === 0) {
              return <Text color="subtle">Every installed plugin is on the latest version in the catalogue.</Text>
            }
            return (
              <div className="flex flex-col gap-4">
                <ul aria-label="Plugin updates" className="flex flex-col gap-4">
                  {data.updates.map((update) => (
                    <UpdateRow key={update.moduleName} update={update} />
                  ))}
                </ul>
                <Text size="sm" color="subtle">
                  An update changes the version in Traefik's static configuration. Traefik fetches it on its next
                  restart.
                </Text>
              </div>
            )
          }}
        </QueryState>
      </ContentBlock.Content>
    </ContentBlock>
  )
}
