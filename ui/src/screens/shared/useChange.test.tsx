import { QueryClient, QueryClientProvider, useQuery } from '@tanstack/react-query'
import { renderHook, waitFor } from '@testing-library/react'
import type { ReactNode } from 'react'
import { describe, expect, it } from 'vitest'

import { keys } from '@/api/keys'
import { Toast } from '@/design-system/components/Toast'

import { useChange } from './useChange'

// CodeRabbit on PR 145: the status can wait on Traefik or Pangolin, and a
// change waited for its refresh, so a write that had gone through could stay
// pending with no success message.
describe('useChange', () => {
  it('finishes a change without waiting for the status refresh', async () => {
    const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } })
    let statusCalls = 0
    const wrapper = ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={client}>
        <Toast.Provider>{children}</Toast.Provider>
      </QueryClientProvider>
    )
    const { result } = renderHook(
      () => {
        // The status is on screen, and its next read never answers.
        useQuery({
          queryKey: keys.system.proxyStatus,
          queryFn: () => {
            statusCalls++
            return statusCalls === 1 ? Promise.resolve({}) : new Promise<never>(() => {})
          },
        })
        return useChange(async () => 'ok', { invalidate: [keys.system.proxyStatus], success: 'Saved' })
      },
      { wrapper },
    )
    await waitFor(() => expect(statusCalls).toBe(1))
    result.current.mutate(undefined)
    await waitFor(() => expect(result.current.isSuccess).toBe(true))
    expect(statusCalls).toBe(2)
  })
})
