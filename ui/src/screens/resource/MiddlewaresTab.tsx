import type { Resource } from '@/api/resources'
import { Banner } from '@/design-system/components/Banner'

import { AttachedMiddlewares } from './AttachedMiddlewares'
import { ExternalMiddlewares } from './ExternalMiddlewares'
import { EntrypointMiddlewares, EntrypointProblems } from '../shared/Entrypoints'
import { GatewayPanel } from './GatewayPanel'

export function MiddlewaresTab({ resource }: { resource: Resource }) {
  return (
    <div className="flex flex-col gap-4 pt-4">
      {resource.status === 'disabled' ? (
        <Banner type="info" title="This resource is disabled">
          Pangolin no longer publishes it, so nothing can be added until it is back.
        </Banner>
      ) : null}
      <EntrypointProblems entrypoints={resource.entrypoints} />
      <EntrypointMiddlewares entrypoints={resource.entrypoints} />
      <GatewayPanel resource={resource} />
      <AttachedMiddlewares resource={resource} />
      <ExternalMiddlewares resource={resource} />
    </div>
  )
}
