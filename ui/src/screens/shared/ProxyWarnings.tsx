import { useQuery } from '@tanstack/react-query'

import { keys } from '@/api/keys'
import { systemApi, type ProxyWarning } from '@/api/system'
import { Banner } from '@/design-system/components/Banner'
import { Text } from '@/design-system/components/Text'

export interface WarningScope {
  resourceId?: string
  middlewareId?: string
}

/** The warnings about one resource or one middleware, or all of them when no scope is given. */
export function warningsFor(warnings: ProxyWarning[], { resourceId, middlewareId }: WarningScope): ProxyWarning[] {
  return warnings.filter(
    (warning) =>
      (resourceId === undefined || warning.resource_id === resourceId) &&
      (middlewareId === undefined || warning.middleware === middlewareId),
  )
}

/**
 * What the config proxy noticed on its last build, optionally only for one
 * resource or one middleware. The server writes each message for people, so
 * it is shown as it comes. Nothing is drawn when there is nothing to say.
 */
export function ProxyWarnings({ resourceId, middlewareId }: WarningScope) {
  const status = useQuery({ queryKey: keys.system.proxyStatus, queryFn: systemApi.proxyStatus })
  if (!status.data) return null

  const warnings = warningsFor(status.data.warnings, { resourceId, middlewareId })
  if (warnings.length === 0) return null
  const scoped = resourceId !== undefined || middlewareId !== undefined

  const title =
    warnings.length === 1
      ? 'One thing to know about the proxy config'
      : `${warnings.length} things to know about the proxy config`
  return (
    <Banner type="warning" title={title}>
      <ul className="flex flex-col gap-1">
        {warnings.map((warning, index) => (
          <li key={`${warning.code}-${index}`}>
            <Text size="sm" color="inherit">
              {warning.router && !scoped ? `${warning.router}: ` : ''}
              {warning.message}
            </Text>
          </li>
        ))}
      </ul>
    </Banner>
  )
}

/** Whether Pangolin's own mutual TLS covers a resource, which puts its TLS settings out of our hands. */
export function usePangolinMTLS(resourceId: string): boolean {
  const status = useQuery({ queryKey: keys.system.proxyStatus, queryFn: systemApi.proxyStatus })
  return (status.data?.warnings ?? []).some(
    (warning) => warning.resource_id === resourceId && warning.code === 'pangolin_mtls',
  )
}
