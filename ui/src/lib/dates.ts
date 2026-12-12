const formatter = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium' })

/** A server timestamp as a date, or a dash when there is none or it cannot be read. */
export function formatDate(value: string | null | undefined): string {
  if (!value) return '—'
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? '—' : formatter.format(date)
}

/** Whether a timestamp is in the past, relative to `now`. */
export function isPast(value: string | null | undefined, now: Date = new Date()): boolean {
  if (!value) return false
  const date = new Date(value)
  return !Number.isNaN(date.getTime()) && date.getTime() < now.getTime()
}
