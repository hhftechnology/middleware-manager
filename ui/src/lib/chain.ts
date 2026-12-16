/** One middleware attached to a resource, as the resource list reports it. */
export interface AttachedMiddleware {
  id: string
  name: string
  priority: number
}

/**
 * Reads the attached middlewares from the "id:name:priority,..." form the
 * server sends with each resource. The name may itself hold a colon, so the
 * id is the first field and the priority the last. Highest priority first,
 * which is the order Traefik runs them in.
 */
export function parseAttached(value: string): AttachedMiddleware[] {
  const out: AttachedMiddleware[] = []
  for (const entry of value.split(',')) {
    const first = entry.indexOf(':')
    const last = entry.lastIndexOf(':')
    if (first <= 0 || last === first) continue
    const priority = Number(entry.slice(last + 1))
    if (!Number.isInteger(priority)) continue
    out.push({ id: entry.slice(0, first), name: entry.slice(first + 1, last), priority })
  }
  return out.toSorted((a, b) => b.priority - a.priority || a.name.localeCompare(b.name))
}
