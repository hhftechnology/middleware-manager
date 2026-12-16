import { QueryClient } from '@tanstack/react-query'

import { ApiError } from '@/api/client'

/**
 * Retries once, and only what a retry can fix: a dropped connection or a
 * server error. A 4xx answer will be the same the second time.
 */
export function shouldRetry(failureCount: number, error: unknown): boolean {
  if (failureCount >= 1) return false
  if (error instanceof ApiError) return error.status === 0 || error.status >= 500
  return false
}

export function createQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: { retry: shouldRetry, refetchOnWindowFocus: true, staleTime: 5_000 },
      mutations: { retry: false },
    },
  })
}
