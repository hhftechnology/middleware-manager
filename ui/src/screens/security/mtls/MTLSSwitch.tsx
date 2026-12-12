import { ShieldCheck } from 'lucide-react'

import { keys } from '@/api/keys'
import { mtlsApi, type MTLSConfig } from '@/api/mtls'
import { ChangeError } from '@/components/ChangeError'
import { ToggleRow } from '@/components/ToggleRow'
import { ContentBlock } from '@/design-system/components/ContentBlock'

import { useChange } from '../../shared/useChange'

/** The main switch: with it off, no resource asks for a client certificate. */
export function MTLSSwitch({ config }: { config: MTLSConfig }) {
  const toggle = useChange((on: boolean) => mtlsApi.setEnabled(on), {
    invalidate: [keys.mtls.all, keys.resources.all, keys.system.proxyStatus],
    success: (on) => `Mutual TLS turned ${on ? 'on' : 'off'}`,
  })
  return (
    <ContentBlock headingLevel={2}>
      <ContentBlock.Header icon={ShieldCheck}>Mutual TLS</ContentBlock.Header>
      <ContentBlock.Content>
        <div className="flex flex-col gap-4">
          <ChangeError error={toggle.error} />
          <ToggleRow
            label="Mutual TLS"
            description={`Lets resources ask visitors for a client certificate. ${config.client_count} client ${
              config.client_count === 1 ? 'certificate' : 'certificates'
            } issued.`}
            enabled={config.enabled}
            pending={toggle.isPending}
            onChange={(on) => toggle.mutate(on)}
            lockedReason={!config.enabled && !config.has_ca ? 'Create a certificate authority first.' : undefined}
          />
        </div>
      </ContentBlock.Content>
    </ContentBlock>
  )
}
