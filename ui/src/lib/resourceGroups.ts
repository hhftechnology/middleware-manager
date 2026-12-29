import type { GatewayTarget, Resource } from '@/api/resources'

import { parseAttached, parseExternalAttached } from './chain'

/**
 * Pangolin serves one browser gateway (an SSH, VNC or RDP resource used from
 * the browser) as several routers on one host: the page, its assets and the
 * protocol's connection path, or two maintenance routers while it is in
 * maintenance. Middleware Manager keeps each router as its own resource, with
 * its own middlewares, and the server names the gateway each belongs to. This
 * file turns that into what a person counts: one logical resource per
 * Pangolin resource, with its routers kept inspectable underneath.
 */

export const GATEWAY_KIND = 'browser_gateway'

/** The order a gateway's routers are listed in, and what each is called. */
const ROLES: readonly { role: string; label: string }[] = [
  { role: 'ui', label: 'Gateway page' },
  { role: 'ssh', label: 'SSH connection' },
  { role: 'vnc', label: 'VNC connection' },
  { role: 'rdp', label: 'RDP connection' },
  { role: 'assets', label: 'Page assets' },
  { role: 'maintenance', label: 'Maintenance page' },
  { role: 'maintenance_assets', label: 'Maintenance page assets' },
]

const PROTOCOLS = ['ssh', 'vnc', 'rdp'] as const

/** What a gateway router does, in words; empty for a role this version does not know. */
export function gatewayRoleLabel(role: string): string {
  return ROLES.find((item) => item.role === role)?.label ?? ''
}

/** Where a router of this role is listed; an unknown role goes last. */
export function roleOrder(role: string): number {
  const index = ROLES.findIndex((item) => item.role === role)
  return index === -1 ? ROLES.length : index
}

/** A resource as a person counts it: one router, or every router of one browser gateway. */
export interface LogicalResource {
  /** Unique in a list: the gateway's key and status, or the router's own id. */
  key: string
  kind: 'router' | 'gateway'
  host: string
  status: string
  source_type: string
  /** The routers, page first; one for an ordinary resource. */
  routers: Resource[]
  /** The router a click opens: the gateway page when there is one. */
  primary: Resource
  /** Pangolin's resource id for a gateway, 0 otherwise. */
  gatewayId: number
  /** The protocols a gateway serves, such as ["ssh"]. */
  protocols: string[]
}

/** Pangolin's resource id from a gateway key such as "pangolin:browser-gateway:17". */
export function gatewayIdOf(groupKey: string): number {
  const match = /^pangolin:browser-gateway:([1-9][0-9]*)$/.exec(groupKey)
  return match ? Number(match[1]) : 0
}

/**
 * Groups resources into logical resources. Only routers the server put in the
 * same gateway are grouped, and active and disabled routers never share a row,
 * so nothing is grouped by host, name or path here. Order follows the input.
 */
export function logicalResources(resources: readonly Resource[]): LogicalResource[] {
  const out: LogicalResource[] = []
  const gateways = new Map<string, LogicalResource>()
  for (const resource of resources) {
    const gatewayId = resource.group_kind === GATEWAY_KIND ? gatewayIdOf(resource.group_key) : 0
    if (gatewayId === 0) {
      out.push({
        key: resource.id,
        kind: 'router',
        host: resource.host,
        status: resource.status,
        source_type: resource.source_type,
        routers: [resource],
        primary: resource,
        gatewayId: 0,
        protocols: [],
      })
      continue
    }
    const key = `${resource.group_key}|${resource.status}`
    let group = gateways.get(key)
    if (!group) {
      group = {
        key,
        kind: 'gateway',
        host: resource.host,
        status: resource.status,
        source_type: resource.source_type,
        routers: [],
        primary: resource,
        gatewayId,
        protocols: [],
      }
      gateways.set(key, group)
      out.push(group)
    }
    group.routers.push(resource)
  }
  for (const group of gateways.values()) {
    group.routers = group.routers.toSorted(
      (a, b) => roleOrder(a.group_role) - roleOrder(b.group_role) || a.id.localeCompare(b.id),
    )
    group.primary = group.routers[0]
    group.protocols = PROTOCOLS.filter((protocol) => group.routers.some((router) => router.group_role === protocol))
  }
  return out
}

/** Case-insensitive match on the host and on every router's id. */
export function matchesLogical(resource: LogicalResource, query: string): boolean {
  const needle = query.trim().toLowerCase()
  if (needle === '') return true
  return (
    resource.host.toLowerCase().includes(needle) ||
    resource.routers.some((router) => router.pangolin_router_id.toLowerCase().includes(needle))
  )
}

/** One middleware across a gateway's routers. */
export interface GatewayMiddleware {
  /** Unique in the list: made here and from other providers apart. */
  key: string
  target: GatewayTarget
  name: string
  /** The highest priority it runs at on this gateway, so filling the gaps keeps its order. */
  priority: number
  /** The routers that have it. */
  on: Resource[]
  /** The routers that do not. */
  missing: Resource[]
}

/**
 * Every middleware on any router of a gateway, made here or from another
 * provider (such as crowdsec@file), with where it is and is not, by name.
 */
export function gatewayMiddlewares(routers: readonly Resource[]): GatewayMiddleware[] {
  const byKey = new Map<string, GatewayMiddleware>()
  const add = (key: string, target: GatewayTarget, name: string, priority: number, router: Resource) => {
    const entry = byKey.get(key) ?? { key, target, name, priority, on: [], missing: [] }
    if (!entry.on.includes(router)) entry.on.push(router)
    entry.priority = Math.max(entry.priority, priority)
    byKey.set(key, entry)
  }
  for (const router of routers) {
    for (const attached of parseAttached(router.middlewares)) {
      add(`manager:${attached.id}`, { kind: 'manager', id: attached.id }, attached.name, attached.priority, router)
    }
    for (const attached of parseExternalAttached(router.external_middlewares)) {
      add(`external:${attached.name}`, { kind: 'external', name: attached.name }, attached.name, attached.priority, router)
    }
  }
  for (const entry of byKey.values()) {
    entry.missing = routers.filter((router) => !entry.on.includes(router))
  }
  return [...byKey.values()].toSorted((a, b) => a.name.localeCompare(b.name))
}

/**
 * The disabled routers of browser gateways that Pangolin still serves: their
 * gateway has an active router (its maintenance routers, say) and no active
 * resource holds their router name. They are disabled only while the gateway
 * is in maintenance mode and come back with their middlewares, so deleting
 * them with the routers that are gone for good would lose those.
 */
export function dormantGatewayRouters(disabled: readonly Resource[], active: readonly Resource[]): Resource[] {
  const liveGateways = new Set(active.filter((resource) => resource.group_kind === GATEWAY_KIND).map((resource) => resource.group_key))
  const liveRouters = new Set(active.map((resource) => resource.pangolin_router_id))
  return disabled.filter(
    (resource) =>
      resource.group_kind === GATEWAY_KIND && liveGateways.has(resource.group_key) && !liveRouters.has(resource.pangolin_router_id),
  )
}

/** Whether a gateway's routers run different middlewares, so part of it is not covered. */
export function gatewayCoverageDiffers(routers: readonly Resource[]): boolean {
  return gatewayMiddlewares(routers).some((entry) => entry.missing.length > 0)
}

/** How a gateway is described in a list: "Browser gateway, SSH". */
export function gatewayDescription(resource: LogicalResource): string {
  const protocols = resource.protocols.map((protocol) => protocol.toUpperCase()).join(', ')
  return protocols ? `Browser gateway, ${protocols}` : 'Browser gateway'
}
