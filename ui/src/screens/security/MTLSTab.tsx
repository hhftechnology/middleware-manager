import { useQuery } from '@tanstack/react-query'
import { useNavigate } from 'react-router'

import { keys } from '@/api/keys'
import { mtlsApi } from '@/api/mtls'
import { QueryState } from '@/components/QueryState'
import { Banner } from '@/design-system/components/Banner'
import { Button } from '@/design-system/components/Button'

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
  const navigate = useNavigate()

  return (
    <div className="flex flex-col gap-4 pt-4">
      {plugin.data && !plugin.data.installed ? (
        <Banner
          type="warning"
          title="The mtlswhitelist plugin is not installed"
          action={
            <Button appearance="secondary" size="small" onClick={() => void navigate('/plugins/catalogue')}>
              Open the catalogue
            </Button>
          }
        >
          Resources with mutual TLS need it to check certificates. Install it from the plugin catalogue, then restart
          Traefik.
        </Banner>
      ) : null}
      {plugin.data?.installed && plugin.data.supports_revocation === false ? (
        <Banner type="warning" title="Traefik does not refuse revoked certificates yet">
          Traefik loads the mtlswhitelist plugin from {plugin.data.module || 'another module'}. Set its moduleName to{' '}
          {plugin.data.revocation_module ?? 'github.com/hhftechnology/mtlswhitelist'} in Traefik's static configuration
          and restart Traefik once. The plugin settings stay the same.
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
