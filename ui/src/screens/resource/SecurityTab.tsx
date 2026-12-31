import { useQuery } from '@tanstack/react-query'
import { ShieldCheck } from 'lucide-react'

import { keys } from '@/api/keys'
import { mtlsApi } from '@/api/mtls'
import { gatewaysApi, resourcesApi, type Resource } from '@/api/resources'
import { securityApi } from '@/api/security'
import { ChangeError } from '@/components/ChangeError'
import { AppLink } from '@/components/RouterLinks'
import { ToggleRow } from '@/components/ToggleRow'
import { Banner } from '@/design-system/components/Banner'
import { Code } from '@/design-system/components/Code'
import { ContentBlock } from '@/design-system/components/ContentBlock'
import { Divider } from '@/design-system/components/Divider'
import { GATEWAY_KIND, gatewayIdOf } from '@/lib/resourceGroups'

import { usePangolinMTLS } from '../shared/ProxyWarnings'
import { useChange } from '../shared/useChange'
import { routerList } from './GatewayPanel'
import { MTLSRulesForm } from './MTLSRulesForm'

const PANGOLIN_OWNS = 'Pangolin sets this for the resource.'
const PANGOLIN_OVERRULES = 'Not applied while Pangolin covers the resource.'

function turned(on: boolean, what: string): string {
  return `${what} turned ${on ? 'on' : 'off'}`
}

function GatewayMTLSRow({ id, enabled, locked, note }: { id: number; enabled: boolean; locked?: string; note?: string }) {
  const preview = useQuery({
    queryKey: [...keys.resources.all, 'gateway-mtls', id, !enabled],
    queryFn: () => gatewaysApi.setMTLS(id, !enabled, { dryRun: true }),
    enabled: !locked,
  })
  const apply = useChange(
    (revision: string) => gatewaysApi.setMTLS(id, !enabled, { revision }),
    { invalidate: [keys.resources.all, keys.system.proxyStatus], success: turned(!enabled, 'Gateway mutual TLS') },
  )
  const answer = preview.data
  const routers = answer ? [...answer.changed, ...answer.skipped] : []
  const active = routers.filter((router) => router.status === 'active')
  const dormant = routers.filter((router) => router.status === 'disabled')
  const ready = !preview.isError && answer?.dry_run && answer.gateway_id === id && answer.revision && active.length > 0
  return (
    <>
      <ChangeError error={apply.error ?? preview.error} />
      <ToggleRow
        label="Gateway mutual TLS"
        description={
          <>
            This setting applies to every router on this gateway, including new ones. Each router keeps its own rules.
            {active.length ? ` The active routers are ${routerList(active)}.` : null}
            {dormant.length ? ` The same setting applies when these routers return — ${routerList(dormant)}.` : null}
          </>
        }
        enabled={enabled}
        pending={apply.isPending || preview.isFetching}
        lockedReason={locked ?? (ready ? undefined : preview.isPending ? 'Checking router coverage…' : 'Router coverage unavailable.')}
        note={note}
        onChange={() => {
          if (ready) apply.mutate(answer.revision, { onError: () => void preview.refetch() })
        }}
      />
    </>
  )
}

/**
 * A resource's own security settings. Each one changes only what Middleware
 * Manager adds; when Pangolin already handles mutual TLS for the resource,
 * the TLS rows are locked so Pangolin's setup is never changed.
 */
export function SecurityTab({ resource }: { resource: Resource }) {
  const gatewayId = resource.group_kind === GATEWAY_KIND ? gatewayIdOf(resource.group_key) : 0
  const pangolinMTLS = usePangolinMTLS(resource.id)
  const mtls = useQuery({ queryKey: keys.mtls.config, queryFn: mtlsApi.config })
  const security = useQuery({ queryKey: keys.security.config, queryFn: securityApi.config })
  const invalidate = [keys.resources.all, keys.system.proxyStatus]

  const setMTLS = useChange((on: boolean) => resourcesApi.setMTLS(resource.id, on), {
    invalidate,
    success: (on) => turned(on, 'Mutual TLS'),
  })
  const setHardening = useChange((on: boolean) => resourcesApi.setTLSHardening(resource.id, on), {
    invalidate,
    success: (on) => turned(on, 'TLS hardening'),
  })
  const setHeaders = useChange((on: boolean) => resourcesApi.setSecureHeaders(resource.id, on), {
    invalidate,
    success: (on) => turned(on, 'Secure headers'),
  })

  const locked = resource.status !== 'active' ? 'Turn the resource back on in Pangolin to change this.' : undefined
  const mtlsReady = mtls.data?.enabled === true && mtls.data.has_ca
  // A setting Pangolin's mutual TLS overrules cannot be turned on, but one
  // that is already on can still be turned off.
  const mtlsLock =
    locked ??
    (resource.mtls_enabled
      ? undefined
      : pangolinMTLS
        ? PANGOLIN_OWNS
        : !mtlsReady
          ? 'Set up a certificate authority and turn mutual TLS on first.'
          : undefined)
  const hardeningLock =
    locked ??
    (pangolinMTLS && !resource.tls_hardening_enabled ? PANGOLIN_OWNS : undefined) ??
    (resource.mtls_enabled ? 'Mutual TLS already includes TLS hardening.' : undefined)
  const overruled = (enabled: boolean) => (pangolinMTLS && enabled ? PANGOLIN_OVERRULES : undefined)
  const headersLock =
    locked ??
    (!resource.secure_headers_enabled && security.data?.secure_headers_enabled === false
      ? 'Turn secure headers on for all resources first.'
      : undefined)

  return (
    <div className="flex flex-col gap-4 pt-4">
      {pangolinMTLS ? (
        <Banner type="info" title="Pangolin's own mutual TLS covers this resource">
          Its TLS settings stay as Pangolin set them, so mutual TLS and TLS hardening are not changed here.
        </Banner>
      ) : null}
      <ContentBlock headingLevel={2}>
        <ContentBlock.Header
          icon={ShieldCheck}
          actions={<AppLink to="/security/tls">Shared security settings</AppLink>}
        >
          Protection for this resource
        </ContentBlock.Header>
        <ContentBlock.Content>
          <div className="flex flex-col gap-4">
            <ChangeError error={setMTLS.error ?? setHardening.error ?? setHeaders.error} />
            {gatewayId ? (
              <GatewayMTLSRow
                id={gatewayId}
                enabled={resource.mtls_enabled}
                locked={mtlsLock}
                note={overruled(resource.mtls_enabled)}
              />
            ) : (
              <ToggleRow
                label="Mutual TLS"
                description={
                  resource.source_type === 'traefik' ? (
                    <span className="wrap-anywhere">
                      Before enabling, set <Code color="secondary">tls.options</Code> to{' '}
                      <Code color="secondary">mm-mtls-verify@http</Code> on the original router and add{' '}
                      <Code color="secondary">{`${resource.id}-mtlsauth@http`}</Code> as its first middleware. Remove both
                      references there before disabling.
                    </span>
                  ) : 'Visitors must show a client certificate signed by your certificate authority.'
                }
                enabled={resource.mtls_enabled}
                pending={setMTLS.isPending}
                onChange={(on) => setMTLS.mutate(on)}
                lockedReason={mtlsLock}
                note={overruled(resource.mtls_enabled)}
              />
            )}
            <Divider />
            <ToggleRow
              label="TLS hardening"
              description="Only modern TLS versions and ciphers, with post-quantum key exchange preferred."
              enabled={resource.tls_hardening_enabled}
              pending={setHardening.isPending}
              onChange={(on) => setHardening.mutate(on)}
              lockedReason={hardeningLock}
              note={overruled(resource.tls_hardening_enabled)}
            />
            <Divider />
            <ToggleRow
              label="Secure headers"
              description="Adds the shared security headers to every response."
              enabled={resource.secure_headers_enabled}
              pending={setHeaders.isPending}
              onChange={(on) => setHeaders.mutate(on)}
              lockedReason={headersLock}
            />
          </div>
        </ContentBlock.Content>
      </ContentBlock>
      {resource.mtls_enabled && !pangolinMTLS ? <MTLSRulesForm resource={resource} locked={Boolean(locked)} /> : null}
    </div>
  )
}
