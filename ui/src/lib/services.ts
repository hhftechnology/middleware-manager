import type { Service } from '@/api/services'

/** Whether Middleware Manager made the service and serves it, rather than reading it from Pangolin. */
export function isOwnService(service: Service): boolean {
  return service.source_type === 'manual'
}

export function serviceSource(service: Service): string {
  return isOwnService(service) ? 'Made here' : 'From Pangolin'
}
