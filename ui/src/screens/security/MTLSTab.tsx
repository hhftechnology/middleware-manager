import { useQuery } from '@tanstack/react-query'

import { keys } from '@/api/keys'
import { mtlsApi } from '@/api/mtls'
import { QueryState } from '@/components/QueryState'
import { AppLink } from '@/components/RouterLinks'
import { Banner } from '@/design-system/components/Banner'

import { CertificateAuthority } from './mtls/CertificateAuthority'
import { ClientCertificates } from './mtls/ClientCertificates'
import { MTLSSwitch } from './mtls/MTLSSwitch'
import { WhitelistDefaults } from './mtls/WhitelistDefaults'

/**
 * Mutual TLS made by Middleware Manager: a certificate authority, the client
 * certificates it signs, and the default rules. Resources where Pangolin runs
 * its own mutual TLS keep Pangolin's setup; they say so on their Security tab.
 */
export function MTLSTab() {
  const config = useQuery({ queryKey: keys.mtls.config, queryFn: mtlsApi.config })
  const plugin = useQuery({ queryKey: keys.mtls.plugin, queryFn: mtlsApi.pluginCheck })

  return (
    <div className="flex flex-col gap-4 pt-4">
      {plugin.data && !plugin.data.installed ? (
        <Banner type="warning" title="The mtlswhitelist plugin is not installed">
          Resources with mutual TLS need it to check certificates. Install it from the{' '}
          <AppLink to="/plugins/catalogue">plugin catalogue</AppLink>, then restart Traefik.
        </Banner>
      ) : null}
      <QueryState query={config} label="the mutual TLS settings" rows={4}>
        {(data) => (
          <>
            <MTLSSwitch config={data} />
            <CertificateAuthority config={data} />
            {data.has_ca ? <ClientCertificates /> : null}
            {data.has_ca ? <WhitelistDefaults /> : null}
          </>
        )}
      </QueryState>
    </div>
  )
}
