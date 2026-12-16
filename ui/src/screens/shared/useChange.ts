import { useMutation, useQueryClient, type QueryKey } from '@tanstack/react-query'

import { Toast } from '@/design-system/components/Toast'

export interface ChangeOptions<TArgs, TResult> {
  /** The caches the change makes stale. Each is refreshed before the toast. */
  invalidate: readonly QueryKey[]
  /**
   * Caches the change ends, such as a deleted middleware's own entry. They are
   * left out of the refresh, so the screen still showing the deleted thing
   * does not ask the server for it again on its way out.
   */
  forget?: readonly QueryKey[]
  /** What the toast says once the server has taken the change. */
  success: string | ((args: TArgs, result: TResult) => string)
}

/** Whether a cache key starts with one of the keys a change ends. */
function within(key: QueryKey, ended: readonly QueryKey[]) {
  return ended.some((prefix) => prefix.every((part, index) => key[index] === part))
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
  const ended = options.forget ?? []
  return useMutation({
    mutationFn: fn,
    onSuccess: async (result, args) => {
      await Promise.all(
        options.invalidate.map((queryKey) =>
          client.invalidateQueries({ queryKey, predicate: (query) => !within(query.queryKey, ended) }),
        ),
      )
      const title = typeof options.success === 'string' ? options.success : options.success(args, result)
      toast.add({ type: 'success', title })
    },
  })
}
