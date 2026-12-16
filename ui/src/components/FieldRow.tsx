import type { ReactNode } from 'react'

import { Form } from '@/design-system/components/Form'

/**
 * Fields side by side, with their controls on one line.
 *
 * A Field stacks its label, an optional help line, its control and its
 * message. In a plain Form.Row each Field sizes that stack on its own, so a
 * field with a help line pushed its control below the control beside it.
 * Here every Field spans three rows of the row's grid and takes those rows
 * as a subgrid, so the label blocks share one height, the controls start on
 * one line and the messages sit under them. Below the small breakpoint the
 * fields stack, as Form.Row's do, and nothing needs lining up.
 *
 * Forms put Fields side by side through this, never through Form.Row; the UI
 * rules check that.
 */
export function FieldRow({ children }: { children: ReactNode }) {
  return (
    <Form.Row
      data-slot="field-row"
      className="sm:*:row-span-3 sm:*:grid sm:*:grid-rows-subgrid sm:*:content-start"
    >
      {children}
    </Form.Row>
  )
}
