import type { ReactNode } from 'react'

/**
 * Fields and the button that acts on them, on one line: a choice, its
 * setting and Add. Each Field spans three rows of the grid and takes them as
 * a subgrid, so the labels share one line, the controls another, and the
 * button, which spans the same rows behind an empty label, sits on the
 * controls' line. Each column is as narrow as its content allows, so the
 * controls keep the widths they are given and a help line wraps under its
 * control instead of widening it. Below the small breakpoint the fields and
 * the button stack, the button full width.
 */
export function InlineFields({ children, action }: { children: ReactNode; action: ReactNode }) {
  return (
    <div
      data-slot="inline-fields"
      className="grid gap-4 sm:grid-flow-col sm:auto-cols-min sm:justify-start sm:gap-x-3 sm:gap-y-2 sm:*:row-span-3 sm:*:grid sm:*:grid-rows-subgrid sm:*:content-start"
    >
      {children}
      <div data-slot="inline-fields-action">
        <span aria-hidden="true" />
        <div className="flex *:w-full sm:*:w-auto">{action}</div>
      </div>
    </div>
  )
}
