import { useMutation, useQueryClient, type QueryKey } from '@tanstack/react-query'

import { Toast } from '@/design-system/components/Toast'

export interface ChangeOptions<TArgs, TResult> {
  /** The caches the change makes stale. Each is refreshed before the toast. */
  invalidate: readonly QueryKey[]
  /** What the toast says once the server has taken the change. */
  success: string | ((args: TArgs, result: TResult) => string)
}

/**
 * A change sent to the server: refreshes what it touched, then says it is
 * done. A failure stays on the mutation, for the form that sent it to show
 * next to the fields.
 */
export function useChange<TArgs, TResult>(
  fn: (args: TArgs) => Promise<TResult>,
  options: ChangeOptions<TArgs, TResult>,
) {
  const client = useQueryClient()
  const toast = Toast.useToast()
  return useMutation({
    mutationFn: fn,
    onSuccess: async (result, args) => {
      await Promise.all(options.invalidate.map((queryKey) => client.invalidateQueries({ queryKey })))
      const title = typeof options.success === 'string' ? options.success : options.success(args, result)
      toast.add({ type: 'success', title })
    },
  })
}
