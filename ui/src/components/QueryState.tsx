import type { ReactNode } from 'react'
import type { UseQueryResult } from '@tanstack/react-query'

import { Banner } from '@/design-system/components/Banner'
import { Button } from '@/design-system/components/Button'
import { Skeleton } from '@/design-system/components/Skeleton'

export function errorMessage(error: unknown): string {
  return error instanceof Error ? error.message : 'Something went wrong.'
}

/** Stand-in rows while a list or a form loads, announced once. */
export function LoadingRows({ label, rows = 3 }: { label: string; rows?: number }) {
  return (
    <output aria-label={`Loading ${label}`} className="flex flex-col gap-2">
      {Array.from({ length: rows }, (_, index) => (
        <Skeleton key={index} className="h-10 w-full" />
      ))}
    </output>
  )
}

/** A failed load, with the server's reason and a way to try again. */
export function LoadError({ label, error, onRetry }: { label: string; error: unknown; onRetry: () => void }) {
  return (
    <Banner
      type="danger"
      title={`Couldn't load ${label}`}
      action={
        <Button appearance="secondary" size="small" onClick={onRetry}>
          Try again
        </Button>
      }
    >
      {errorMessage(error)}
    </Banner>
  )
}

/**
 * The three states every query passes through. The data is only handed on
 * once it is there, so a screen never draws from a half-loaded value.
 */
export function QueryState<T>({
  query,
  label,
  rows,
  children,
}: {
  query: UseQueryResult<T>
  label: string
  rows?: number
  children: (data: T) => ReactNode
}) {
  if (query.isPending) return <LoadingRows label={label} rows={rows} />
  if (query.isError) return <LoadError label={label} error={query.error} onRetry={() => void query.refetch()} />
  return <>{children(query.data)}</>
}
