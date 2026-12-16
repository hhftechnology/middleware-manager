import { useQuery } from '@tanstack/react-query'

import { keys } from '@/api/keys'
import { mtlsApi } from '@/api/mtls'
import { pluginsApi } from '@/api/plugins'
import { ChangeError } from '@/components/ChangeError'
import { Banner } from '@/design-system/components/Banner'
import { Button } from '@/design-system/components/Button'

import { useChange } from '../../shared/useChange'

export const PLUGIN_MODULE = 'github.com/hhftechnology/mtlswhitelist'
export const PLUGIN_VERSION = 'v0.5.0'

/** Why mutual TLS supports one build of the plugin, in a sentence. */
export const PLUGIN_WHY =
  "Middleware Manager supports only HHF Technology's build of mtlswhitelist. It refuses revoked certificates, checks each certificate against the chain Traefik verified, turns requests away when the revocation list has expired or cannot be read, and trusts X-Forwarded-For only from proxies you list. Other builds do none of these."

/**
 * Says when Traefik's mtlswhitelist plugin is not the one build mutual TLS
 * supports, and installs that build in one step: in place of another build,
 * or as an update to an older release. Traefik loads it on its next restart.
 */
export function PluginBanner() {
  const plugin = useQuery({ queryKey: keys.mtls.plugin, queryFn: mtlsApi.pluginCheck })
  const module = plugin.data?.revocation_module ?? PLUGIN_MODULE
  const version = plugin.data?.required_version ?? PLUGIN_VERSION
  const install = useChange(() => pluginsApi.install(module, version), {
    invalidate: [keys.mtls.plugin, keys.plugins.all],
    success: `${module} ${version} added. Restart Traefik once to load it.`,
  })
  const data = plugin.data
  if (!data) return null
  const status = data.status ?? (!data.installed ? 'missing' : data.supports_revocation === false ? 'other_build' : 'ready')
  if (status === 'ready') return null

  const copy = {
    missing: {
      title: "Install HHF Technology's mtlswhitelist plugin",
      body: `Resources with mutual TLS need it to check certificates. ${PLUGIN_WHY}`,
      action: "Install HHF Technology's build",
    },
    other_build: {
      title: "Switch to HHF Technology's mtlswhitelist plugin",
      body: `Traefik loads mtlswhitelist from ${data.module || 'another module'}, so revoked certificates are still accepted. ${PLUGIN_WHY} Switching replaces that entry in Traefik's static configuration; the plugin's settings stay the same.`,
      action: "Switch to HHF Technology's build",
    },
    outdated: {
      title: `Update mtlswhitelist to ${version}`,
      body: `Traefik loads ${module} ${data.version || 'without a version'}. Middleware Manager relies on the checks in ${version} and later. ${PLUGIN_WHY}`,
      action: `Update to ${version}`,
    },
  }[status]

  return (
    <div className="flex flex-col gap-2">
      <Banner
        type="warning"
        title={copy.title}
        action={
          <Button appearance="secondary" size="small" disabled={install.isPending} onClick={() => install.mutate()}>
            {copy.action}
          </Button>
        }
      >
        {copy.body} Install {module} {version}, then restart Traefik once.
      </Banner>
      <ChangeError error={install.error} />
    </div>
  )
}
