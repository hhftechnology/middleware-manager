import { useQuery } from '@tanstack/react-query'
import { Lock } from 'lucide-react'

import { keys } from '@/api/keys'
import { securityApi } from '@/api/security'
import { ChangeError } from '@/components/ChangeError'
import { QueryState } from '@/components/QueryState'
import { ToggleRow } from '@/components/ToggleRow'
import { ContentBlock } from '@/design-system/components/ContentBlock'
import { Text } from '@/design-system/components/Text'

import { useChange } from '../shared/useChange'

/**
 * Post-quantum TLS. The TLS options Middleware Manager creates already
 * prefer X25519MLKEM768; the switch here makes them require it. Pangolin's
 * own TLS options are never touched, whichever way it is set.
 */
export function TlsTab() {
  const config = useQuery({ queryKey: keys.security.config, queryFn: securityApi.config })
  const setPQ = useChange((on: boolean) => securityApi.toggle('post-quantum-only', on), {
    invalidate: [keys.security.config, keys.system.proxyStatus],
    success: (on) => `Post-quantum only turned ${on ? 'on' : 'off'}`,
  })

  return (
    <div className="flex flex-col gap-4 pt-4">
      <ContentBlock headingLevel={2}>
        <ContentBlock.Header icon={Lock}>Post-quantum key exchange</ContentBlock.Header>
        <ContentBlock.Content>
          <div className="flex flex-col gap-4">
            <Text color="subtle">
              Resources with TLS hardening or mutual TLS use TLS settings made by Middleware Manager. Those settings
              offer X25519MLKEM768 first, so browsers and clients that support post-quantum key exchange use it, and
              older ones still connect.
            </Text>
            <ChangeError error={setPQ.error} />
            <QueryState query={config} label="the TLS settings" rows={1}>
              {(data) => (
                <ToggleRow
                  label="Post-quantum only"
                  description="Refuse clients that cannot use post-quantum key exchange. This needs TLS 1.3, so older clients stop connecting to those resources. Pangolin's own TLS settings stay as they are."
                  enabled={data.post_quantum_only}
                  pending={setPQ.isPending}
                  onChange={(on) => setPQ.mutate(on)}
                />
              )}
            </QueryState>
          </div>
        </ContentBlock.Content>
      </ContentBlock>
    </div>
  )
}
