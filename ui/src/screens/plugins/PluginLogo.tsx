import { Puzzle } from 'lucide-react'

import { Icon } from '@/design-system/components/Icon'

/**
 * The plugin mark every plugin card shows: one icon drawn in the page, so
 * nothing is fetched for it and the image carries no logos. Decorative: the
 * card's heading names the plugin.
 */
export function PluginLogo() {
  return (
    <span
      aria-hidden="true"
      data-testid="plugin-logo"
      className="flex size-10 shrink-0 items-center justify-center rounded-container-inner bg-surface-background-emphasized text-content-inverse"
    >
      <Icon icon={Puzzle} size="x-large" />
    </span>
  )
}
