import { useMutation, useQueryClient, type QueryKey } from '@tanstack/react-query'

import { keys } from '@/api/keys'
import { Toast } from '@/design-system/components/Toast'

export interface ChangeOptions<TArgs, TResult> {
  /** The caches the change makes stale. Each is refreshed before the toast, except the proxy status, which is refreshed alongside it. */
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
  const refresh = (queryKey: QueryKey) =>
    client.invalidateQueries({ queryKey, predicate: (query) => !within(query.queryKey, ended) })
  return useMutation({
    mutationFn: fn,
    onSuccess: async (result, args) => {
      // The status can wait on Traefik or Pangolin, so it is refreshed
      // without holding the change: the write has gone through either way.
      const later = options.invalidate.filter((queryKey) => within(queryKey, [keys.system.proxyStatus]))
      for (const queryKey of later) void refresh(queryKey)
      await Promise.all(options.invalidate.filter((queryKey) => !later.includes(queryKey)).map(refresh))
      const title = typeof options.success === 'string' ? options.success : options.success(args, result)
      toast.add({ type: 'success', title })
    },
  })
}
