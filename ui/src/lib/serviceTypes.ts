import type { JsonObject } from './json'
import type { TypeInfo } from './middlewareTypes'

/** Every service type the server accepts, with a working starting configuration. */
export const SERVICE_TYPES = {
  loadBalancer: {
    label: 'Load balancer',
    description: 'Sends traffic to one or more servers.',
    example: { servers: [{ url: 'http://app:80' }] },
  },
  weighted: {
    label: 'Weighted',
    description: 'Splits traffic between services by weight.',
    example: { services: [{ name: 'service-a@file', weight: 3 }, { name: 'service-b@file', weight: 1 }] },
  },
  mirroring: {
    label: 'Mirroring',
    description: 'Copies a share of traffic to other services.',
    example: { service: 'main@file', mirrors: [{ name: 'copy@file', percent: 10 }] },
  },
  failover: {
    label: 'Failover',
    description: 'Uses a fallback service when the main one is down.',
    example: { service: 'main@file', fallback: 'backup@file' },
  },
} as const satisfies Record<string, TypeInfo>

export type ServiceType = keyof typeof SERVICE_TYPES

export function isServiceType(value: string): value is ServiceType {
  return Object.hasOwn(SERVICE_TYPES, value)
}

export function serviceTypeLabel(value: string): string {
  return isServiceType(value) ? SERVICE_TYPES[value].label : value
}

export function serviceExample(value: string): JsonObject {
  return isServiceType(value) ? SERVICE_TYPES[value].example : {}
}
