import { Banner } from '@/design-system/components/Banner'

import { errorMessage } from './QueryState'

/** The server's reason a change was refused, shown beside the form that sent it. */
export function ChangeError({ error }: { error: unknown }) {
  if (!error) return null
  return (
    <Banner type="danger" title="That change was not saved">
      {errorMessage(error)}
    </Banner>
  )
}
