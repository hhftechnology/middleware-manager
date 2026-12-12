import type { Service } from '@/api/services'

/**
 * Whether Middleware Manager keeps the service, rather than reading it from
 * Pangolin. Pangolin's services are the ones the service watcher records; the
 * templates shipped with the manager and the services made here are both ours
 * to change.
 */
export function isOwnService(service: Service): boolean {
  return service.source_type !== 'pangolin'
}

const SOURCE_LABELS: Record<string, string> = {
  manual: 'Made here',
  pangolin: 'From Pangolin',
}

/** Where a service came from, in the words the services list uses. */
export function serviceSource(service: Service): string {
  return SOURCE_LABELS[service.source_type] ?? 'Template'
}
