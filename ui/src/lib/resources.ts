import type { Resource, ResourceStatusFilter } from '@/api/resources'

import { parseAttached, parseExternalAttached } from './chain'

export const STATUS_FILTERS: readonly ResourceStatusFilter[] = ['active', 'disabled', 'all']

/** The filter in the address, falling back to active ones for anything unknown. */
export function readStatusFilter(value: string | null): ResourceStatusFilter {
  return STATUS_FILTERS.find((filter) => filter === value) ?? 'active'
}

/** The protections a resource has turned on, in words for a table cell. */
export function protections(resource: Resource): string[] {
  const out: string[] = []
  if (resource.mtls_enabled) out.push('mTLS')
  if (resource.tls_hardening_enabled) out.push('TLS hardening')
  if (resource.secure_headers_enabled) out.push('Secure headers')
  return out
}

/** How many middlewares a resource names: its own and those from other providers. */
export function middlewareCount(resource: Resource): number {
  return parseAttached(resource.middlewares).length + parseExternalAttached(resource.external_middlewares).length
}

/** Case-insensitive match on the host and the Pangolin router id. */
export function matchesQuery(resource: Resource, query: string): boolean {
  const needle = query.trim().toLowerCase()
  if (needle === '') return true
  return (
    resource.host.toLowerCase().includes(needle) || resource.pangolin_router_id.toLowerCase().includes(needle)
  )
}

/** For each middleware id, the resources it is attached to, so a list can show where it is used. */
export function usageByMiddleware(resources: Resource[]): Map<string, Resource[]> {
  const usage = new Map<string, Resource[]>()
  for (const resource of resources) {
    for (const attached of parseAttached(resource.middlewares)) {
      const users = usage.get(attached.id) ?? []
      users.push(resource)
      usage.set(attached.id, users)
    }
  }
  return usage
}

/** The name a person knows a resource by. */
export function resourceName(resource: Resource): string {
  return resource.host || resource.pangolin_router_id
}
