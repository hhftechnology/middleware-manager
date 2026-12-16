import type { Resource } from '@/api/resources'
import { Banner } from '@/design-system/components/Banner'

import { AttachedMiddlewares } from './AttachedMiddlewares'
import { ExternalMiddlewares } from './ExternalMiddlewares'

export function MiddlewaresTab({ resource }: { resource: Resource }) {
  return (
    <div className="flex flex-col gap-4 pt-4">
      {resource.status === 'disabled' ? (
        <Banner type="info" title="This resource is disabled">
          Pangolin no longer publishes it, so nothing can be added until it is back.
        </Banner>
      ) : null}
      <AttachedMiddlewares resource={resource} />
      <ExternalMiddlewares resource={resource} />
    </div>
  )
}
