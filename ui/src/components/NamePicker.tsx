import { Combobox, type ComboboxItemData, type ComboboxItemGroup } from '@/design-system/components/Combobox'
import { width } from '@/lib/widths'

export interface NameOption {
  value: string
  label: string
  /** The heading the option sits under, such as where it comes from. */
  group?: string
}

export interface NamePickerProps {
  options: readonly NameOption[]
  value: string | null
  onChange: (value: string | null) => void
  placeholder: string
  /** What the search box inside the list says, such as "Search middlewares". */
  searchPlaceholder: string
  /** Shown when typing matches nothing. */
  emptyMessage?: string
}

/**
 * One choice among many named things, such as a middleware or a service: a
 * list long enough that typing to filter it beats scrolling. Options with a
 * group are listed under its heading, in the order the groups first appear.
 */
export function NamePicker({ options, value, onChange, placeholder, searchPlaceholder, emptyMessage }: NamePickerProps) {
  const items: ComboboxItemData[] = options.map((option) => ({ value: option.value, label: option.label }))
  const grouped = options.some((option) => option.group !== undefined)
  const byGroup = new Map<string, ComboboxItemData[]>()
  for (const option of options) {
    const heading = option.group ?? 'Other'
    byGroup.set(heading, [...(byGroup.get(heading) ?? []), { value: option.value, label: option.label }])
  }
  const groups: ComboboxItemGroup[] = [...byGroup].map(([heading, rows]) => ({ value: heading, items: rows }))
  const selected = items.find((item) => item.value === value) ?? null
  return (
    <Combobox
      className={width.name}
      items={grouped ? groups : items}
      placeholder={placeholder}
      searchPlaceholder={searchPlaceholder}
      searchLabel={searchPlaceholder}
      emptyMessage={emptyMessage ?? 'Nothing matches that search.'}
      value={selected}
      onValueChange={(next) => onChange(next && !Array.isArray(next) ? String(next.value) : null)}
    />
  )
}
