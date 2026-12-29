import { describe, expect, it } from 'vitest'

import type { Resource } from '@/api/resources'
import { makeResource } from '@/test/fixtures'

import {
  gatewayCoverageDiffers,
  gatewayDescription,
  gatewayIdOf,
  gatewayMiddlewares,
  gatewayRoleLabel,
  logicalResources,
  matchesLogical,
} from './resourceGroups'

function gatewayRouter(gateway: number, role: string, overrides: Partial<Resource> = {}): Resource {
  return makeResource({
    id: `gw${gateway}-${role}`,
    pangolin_router_id: `bg-r${gateway}-${role}-router-auth`,
    host: `gw${gateway}.example.test`,
    group_key: `pangolin:browser-gateway:${gateway}`,
    group_kind: 'browser_gateway',
    group_role: role,
    ...overrides,
  })
}

/** 16 ordinary resources and 4 single-protocol gateways: 28 routers, 20 Pangolin resources. */
function reportedScenario(): Resource[] {
  const out: Resource[] = []
  for (let i = 1; i <= 16; i++) {
    out.push(makeResource({ id: `app${i}`, pangolin_router_id: `${i}-App-${i}-router-auth`, host: `app${i}.example.test` }))
  }
  for (const [gateway, protocol] of [
    [17, 'ssh'],
    [18, 'vnc'],
    [19, 'rdp'],
    [20, 'ssh'],
  ] as const) {
    for (const role of ['assets', protocol, 'ui']) out.push(gatewayRouter(gateway, role))
  }
  return out
}

describe('logicalResources', () => {
  it('counts 20 logical resources for 28 routers and keeps every router', () => {
    const routers = reportedScenario()
    const logical = logicalResources(routers)
    expect(routers).toHaveLength(28)
    expect(logical).toHaveLength(20)
    expect(logical.flatMap((resource) => resource.routers.map((router) => router.id)).toSorted()).toEqual(
      routers.map((router) => router.id).toSorted(),
    )
    const gateway = logical.find((resource) => resource.gatewayId === 18)
    expect(gateway).toMatchObject({ kind: 'gateway', host: 'gw18.example.test', protocols: ['vnc'] })
    // The page first, then the connection, then the assets.
    expect(gateway?.routers.map((router) => router.group_role)).toEqual(['ui', 'vnc', 'assets'])
    expect(gateway?.primary.id).toBe('gw18-ui')
    expect(new Set(logical.map((resource) => resource.key)).size).toBe(20)
  })

  it('lists a mixed-protocol gateway once with every protocol', () => {
    const [gateway] = logicalResources(['rdp', 'ui', 'ssh', 'vnc', 'assets'].map((role) => gatewayRouter(5, role)))
    expect(gateway.protocols).toEqual(['ssh', 'vnc', 'rdp'])
    expect(gatewayDescription(gateway)).toBe('Browser gateway, SSH, VNC, RDP')
  })

  it('keeps maintenance routers together and leads with the maintenance page', () => {
    const [gateway] = logicalResources([gatewayRouter(7, 'maintenance_assets'), gatewayRouter(7, 'maintenance')])
    expect(gateway.routers.map((router) => router.group_role)).toEqual(['maintenance', 'maintenance_assets'])
    expect(gatewayDescription(gateway)).toBe('Browser gateway')
  })

  it('never groups active with disabled routers, or by host', () => {
    const logical = logicalResources([
      gatewayRouter(3, 'ui'),
      gatewayRouter(3, 'ssh', { status: 'disabled' }),
      // Same host, no gateway: an unrelated path router stays on its own.
      makeResource({ id: 'docs', pangolin_router_id: '3-docs-router-auth', host: 'gw3.example.test' }),
      makeResource({ id: 'docs-api', pangolin_router_id: '3-docs-api-router-auth', host: 'gw3.example.test' }),
    ])
    expect(logical.map((resource) => [resource.kind, resource.status, resource.routers.length])).toEqual([
      ['gateway', 'active', 1],
      ['gateway', 'disabled', 1],
      ['router', 'active', 1],
      ['router', 'active', 1],
    ])
  })

  it('treats a row with a key it cannot read as its own resource', () => {
    for (const group_key of ['', 'pangolin:browser-gateway:', 'pangolin:browser-gateway:017', 'other:1']) {
      const [one] = logicalResources([gatewayRouter(1, 'ui', { group_key })])
      expect(one.kind).toBe('router')
    }
    const [unknownKind] = logicalResources([gatewayRouter(1, 'ui', { group_kind: 'something_else' })])
    expect(unknownKind.kind).toBe('router')
  })

  it('reads a resource from a server that sends no group fields', () => {
    const [one] = logicalResources([makeResource()])
    expect(one).toMatchObject({ kind: 'router', gatewayId: 0, protocols: [] })
  })
})

describe('gateway helpers', () => {
  it('reads the gateway id only from a well-formed key', () => {
    expect(gatewayIdOf('pangolin:browser-gateway:17')).toBe(17)
    expect(gatewayIdOf('pangolin:browser-gateway:0')).toBe(0)
    expect(gatewayIdOf('pangolin:browser-gateway:17x')).toBe(0)
  })

  it('names each role, and nothing for an unknown one', () => {
    expect(gatewayRoleLabel('ssh')).toBe('SSH connection')
    expect(gatewayRoleLabel('maintenance_assets')).toBe('Maintenance page assets')
    expect(gatewayRoleLabel('telnet')).toBe('')
  })

  it('matches the host or any router id', () => {
    const [gateway] = logicalResources([gatewayRouter(9, 'ui'), gatewayRouter(9, 'ssh')])
    expect(matchesLogical(gateway, 'GW9.example')).toBe(true)
    expect(matchesLogical(gateway, 'ssh-router')).toBe(true)
    expect(matchesLogical(gateway, '  ')).toBe(true)
    expect(matchesLogical(gateway, 'vnc')).toBe(false)
  })

  it('shows which routers lack a middleware the others have', () => {
    const routers = [
      gatewayRouter(9, 'ui', { middlewares: 'crowdsec:Crowdsec:200,rate-limit:Rate Limit:100' }),
      gatewayRouter(9, 'ssh', { middlewares: 'rate-limit:Rate Limit:100' }),
      gatewayRouter(9, 'assets', { middlewares: 'rate-limit:Rate Limit:100' }),
    ]
    const coverage = gatewayMiddlewares(routers)
    expect(coverage.map((entry) => [entry.name, entry.on.length, entry.missing.map((router) => router.group_role)])).toEqual([
      ['Crowdsec', 1, ['ssh', 'assets']],
      ['Rate Limit', 3, []],
    ])
    expect(gatewayCoverageDiffers(routers)).toBe(true)
    expect(gatewayCoverageDiffers(routers.map((router) => ({ ...router, middlewares: '' })))).toBe(false)
  })

  // Review finding 7: a middleware from another provider counts too, so a
  // gateway with crowdsec@file on its page only is shown as not covered.
  it('counts middlewares from other providers apart from those made here', () => {
    const routers = [
      gatewayRouter(9, 'ui', { middlewares: 'crowdsec:Crowdsec:200', external_middlewares: 'crowdsec@file:150:file' }),
      gatewayRouter(9, 'ssh', { external_middlewares: 'crowdsec@file:300:file' }),
      gatewayRouter(9, 'assets'),
    ]
    const coverage = gatewayMiddlewares(routers)
    expect(coverage.map((entry) => [entry.key, entry.target, entry.priority, entry.missing.map((router) => router.group_role)])).toEqual([
      ['manager:crowdsec', { kind: 'manager', id: 'crowdsec' }, 200, ['ssh', 'assets']],
      ['external:crowdsec@file', { kind: 'external', name: 'crowdsec@file' }, 300, ['assets']],
    ])
    expect(gatewayCoverageDiffers(routers.map((router) => ({ ...router, middlewares: '' })))).toBe(true)
  })
})
