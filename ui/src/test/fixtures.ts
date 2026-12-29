import type { DataSource } from '@/api/datasource'
import type { CataloguePlugin, Plugin } from '@/api/plugins'
import type { Resource } from '@/api/resources'
import type { Service } from '@/api/services'

/** A resource as the server sends it, with every field filled in, changed by `overrides`. */
export function makeResource(overrides: Partial<Resource> = {}): Resource {
  return {
    id: 'app1-router',
    pangolin_router_id: 'app1-router',
    host: 'app1.example.test',
    service_id: 'app1-service',
    org_id: 'org',
    site_id: 'site',
    status: 'active',
    source_type: 'pangolin',
    entrypoints: 'websecure',
    tls_domains: '',
    tcp_enabled: false,
    tcp_entrypoints: '',
    tcp_sni_rule: '',
    custom_headers: '',
    router_priority: 100,
    middlewares: '',
    mtls_enabled: false,
    mtls_rules: '',
    mtls_request_headers: '',
    mtls_reject_message: '',
    mtls_reject_code: 403,
    mtls_refresh_interval: '',
    mtls_external_data: '',
    tls_hardening_enabled: false,
    secure_headers_enabled: false,
    group_key: '',
    group_kind: '',
    group_role: '',
    external_middlewares: '',
    ...overrides,
  }
}

export function makePlugin(overrides: Partial<Plugin> = {}): Plugin {
  return {
    name: 'crowdsec',
    moduleName: 'github.com/maxlerebourg/crowdsec-bouncer-traefik-plugin',
    version: 'v1.4.4',
    type: 'middleware',
    status: 'enabled',
    isInstalled: true,
    usageCount: 0,
    usedBy: [],
    ...overrides,
  }
}

export function makeCataloguePlugin(overrides: Partial<CataloguePlugin> = {}): CataloguePlugin {
  return {
    id: 'p1',
    name: 'crowdsec-bouncer-traefik-plugin',
    displayName: 'CrowdSec Bouncer',
    author: 'maxlerebourg',
    type: 'middleware',
    import: 'github.com/maxlerebourg/crowdsec-bouncer-traefik-plugin',
    summary: 'Blocks bad IPs with CrowdSec',
    latestVersion: 'v1.4.4',
    versions: ['v1.4.4'],
    stars: 300,
    isInstalled: false,
    ...overrides,
  }
}

export function makeService(overrides: Partial<Service> = {}): Service {
  return {
    id: 'svc-1',
    name: 'backend',
    type: 'loadBalancer',
    config: { servers: [{ url: 'http://app:80' }] },
    status: 'active',
    source_type: 'manual',
    ...overrides,
  }
}

export function makeDataSource(overrides: Partial<DataSource> = {}): DataSource {
  return {
    type: 'pangolin',
    url: 'http://pangolin:3001/api/v1',
    basic_auth: { username: '', password_set: false },
    bearer_token_set: false,
    ...overrides,
  }
}
