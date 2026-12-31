import { formatJson } from '@/lib/json'

/**
 * Configuration shown as it is, for something this app reads but does not own.
 * It is a labelled region that takes focus, so keyboard users can scroll it.
 */
export function JsonView({ value, label }: { value: unknown; label: string }) {
  return (
    <section
      aria-label={label}
      tabIndex={0}
      className="max-h-96 overflow-auto rounded-container-inner border border-surface-border bg-surface-background-subtle p-3"
    >
      <pre className="font-mono text-sm text-content-primary">{formatJson(value)}</pre>
    </section>
  )
}
