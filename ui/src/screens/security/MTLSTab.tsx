import { useQuery } from '@tanstack/react-query'

import { keys } from '@/api/keys'
import { mtlsApi } from '@/api/mtls'
import { QueryState } from '@/components/QueryState'

import { CertificateAuthority } from './mtls/CertificateAuthority'
import { ClientCertificates } from './mtls/ClientCertificates'
import { MTLSSwitch } from './mtls/MTLSSwitch'
import { PluginBanner } from './mtls/PluginBanner'
import { WhitelistDefaults } from './mtls/WhitelistDefaults'

/**
 * Mutual TLS made by Middleware Manager: a certificate authority, the client
 * certificates it signs, and the default rules. Resources where Pangolin runs
 * its own mutual TLS keep Pangolin's setup; they say so on their Security tab.
 */
export function MTLSTab() {
  const config = useQuery({ queryKey: keys.mtls.config, queryFn: mtlsApi.config })

  return (
    <div className="flex flex-col gap-4 pt-4">
      <PluginBanner />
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
