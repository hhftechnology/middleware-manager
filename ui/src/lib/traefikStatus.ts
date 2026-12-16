/** Traefik's word for an object's health, in plain words and a badge colour. */
export function liveStatus(status: string | undefined): { label: string; tone: 'green' | 'amber' | 'red' | 'neutral' } {
  switch (status) {
    case 'enabled':
      return { label: 'Enabled', tone: 'green' }
    case 'warning':
      return { label: 'Warning', tone: 'amber' }
    case 'disabled':
      return { label: 'Disabled', tone: 'red' }
    default:
      return { label: 'Not reported', tone: 'neutral' }
  }
}

/** Case-insensitive match against any of the given fields. */
export function matchesAny(fields: readonly (string | undefined | null)[], query: string): boolean {
  const needle = query.trim().toLowerCase()
  if (needle === '') return true
  return fields.some((field) => (field ?? '').toLowerCase().includes(needle))
}
