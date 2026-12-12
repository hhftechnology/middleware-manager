/** Splits a comma separated list as the server stores it, dropping blanks. */
export function splitList(value: string): string[] {
  return value
    .split(',')
    .map((part) => part.trim())
    .filter((part) => part !== '')
}

/** Joins a list back into the stored comma separated form. */
export function joinList(values: readonly string[]): string {
  return values
    .map((v) => v.trim())
    .filter((v) => v !== '')
    .join(',')
}
