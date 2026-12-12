export interface TabName<T extends string = string> {
  value: T
  label: string
}

/** The tab named in the address, falling back to the first one for anything unknown. */
export function readTab<T extends string>(tabs: readonly TabName<T>[], value: string | undefined): T {
  const first = tabs[0]
  if (first === undefined) throw new Error('readTab needs at least one tab')
  return tabs.find((tab) => tab.value === value)?.value ?? first.value
}
