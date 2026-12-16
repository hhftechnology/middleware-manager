import { useState } from 'react'

/** What is wrong with each field of a form, by field name. */
export type Problems<K extends string> = Partial<Record<K, string>>

/**
 * Keeps the problems a form found when it was sent. A field marked invalid
 * stops the form from being sent again, so a field's problem goes the moment
 * the person changes that field: they can fix it and send straight away.
 */
export function useProblems<K extends string>() {
  const [problems, setProblems] = useState<Problems<K>>({})
  return {
    /** Replaces every problem, such as after the form was checked on send. */
    report: (next: Problems<K>) => setProblems(next),
    /** Forgets the problem with one field, once the person changes it. */
    clear: (key: K) =>
      setProblems((current) => (current[key] === undefined ? current : { ...current, [key]: undefined })),
    /** The error props for the Field that holds `key`. */
    field: (key: K) => ({ error: problems[key], invalid: problems[key] !== undefined }),
  }
}
