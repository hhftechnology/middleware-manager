import { useState } from 'react'

import { pluginIconPath } from '@/api/plugins'
import { pluginInitials } from '@/lib/plugins'

export interface PluginLogoProps {
  /** The name the initials are taken from when there is no logo. */
  name: string
  /** The catalogue entry whose logo the server serves, when it has one. */
  catalogueId?: string | undefined
  hasIcon?: boolean | null | undefined
}

/**
 * A plugin's logo, served by Middleware Manager from the catalogue, or its
 * initials on a tile when it has none or the logo does not load. Decorative:
 * the card's heading names the plugin.
 */
export function PluginLogo({ name, catalogueId, hasIcon }: PluginLogoProps) {
  const [failed, setFailed] = useState(false)
  const showImage = Boolean(catalogueId && hasIcon) && !failed
  return (
    <span
      aria-hidden="true"
      data-testid="plugin-logo"
      className="flex size-10 shrink-0 items-center justify-center overflow-hidden rounded-container-inner bg-surface-background-emphasized text-base font-semibold text-content-inverse"
    >
      {showImage && catalogueId ? (
        <img
          src={pluginIconPath(catalogueId)}
          alt=""
          loading="lazy"
          className="size-full bg-surface-background-primary object-contain"
          onError={() => setFailed(true)}
        />
      ) : (
        pluginInitials(name)
      )}
    </span>
  )
}
