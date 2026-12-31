import { afterEach, describe, expect, it, vi } from 'vitest'

import { makeCataloguePlugin, makeDataSource, makePlugin, makeResource, makeService } from '@/test/fixtures'
import { fakeServer, type Answer } from '@/test/server'

import { authApi } from './auth'
import { datasourceApi } from './datasource'
import { middlewaresApi } from './middlewares'
import { mtlsApi } from './mtls'
import { pluginsApi } from './plugins'
import { gatewaysApi, resourcesApi } from './resources'
import { securityApi } from './security'
import { servicesApi } from './services'
import { systemApi } from './system'
import { traefikApi } from './traefik'

afterEach(() => {
  vi.unstubAllGlobals()
})

const counts = { total: 1, warnings: 0, errors: 0 }
const section = { routers: counts, services: counts, middlewares: counts }
const middleware = { id: 'm1', name: 'auth', type: 'basicAuth', config: {} }
const client = { id: 'c1', name: 'laptop', subject: 'CN=laptop', revoked: false, downloaded: false, created_at: '2026-01-01T00:00:00Z' }
const change = { message: 'Restart Traefik', moduleName: 'github.com/x/y' }
const gatewayMTLS = {
  gateway_id: 18,
  middleware_id: '',
  middleware_name: '',
  revision: 'rev18',
  dry_run: true,
  changed: [{ resource_id: 'ui', router: 'bg-r18-ui-router-auth', role: 'ui', status: 'active' }],
  skipped: [],
}
const whitelistInput = {
  rules: [],
  request_headers: {},
  reject_message: '',
  reject_code: 403,
  refresh_interval: '',
  external_data: {},
}

interface Case {
  name: string
  call: () => Promise<unknown>
  method: string
  path: string
  sent?: unknown
  answer?: Answer
  want?: unknown
}

const session = { required: true, authenticated: true }

const cases: Case[] = [
  { name: 'session', call: () => authApi.session(), method: 'GET', path: '/api/auth/session', answer: { body: session }, want: session },
  {
    name: 'sign in',
    call: () => authApi.login('a-token'),
    method: 'POST',
    path: '/api/auth/login',
    sent: { token: 'a-token' },
    answer: { body: session },
    want: session,
  },
  {
    name: 'sign out',
    call: () => authApi.logout(),
    method: 'POST',
    path: '/api/auth/logout',
    answer: { body: { required: true, authenticated: false } },
    want: { required: true, authenticated: false },
  },
  {
    name: 'resources list',
    call: () => resourcesApi.list(),
    method: 'GET',
    path: '/api/resources?status=all',
    answer: { body: [makeResource()] },
    want: [makeResource()],
  },
  {
    name: 'resources list reads null as empty',
    call: () => resourcesApi.list('active'),
    method: 'GET',
    path: '/api/resources?status=active',
    answer: { body: null },
    want: [],
  },
  {
    name: 'resource',
    call: () => resourcesApi.get('a b'),
    method: 'GET',
    path: '/api/resources/a%20b',
    answer: { body: makeResource() },
  },
  {
    name: 'gateway mutual TLS preview',
    call: () => gatewaysApi.setMTLS(18, true, { dryRun: true }),
    method: 'PUT',
    path: '/api/browser-gateways/18/mtls?dry_run=true',
    sent: { mtls_enabled: true },
    answer: { body: gatewayMTLS },
    want: gatewayMTLS,
  },
  {
    name: 'gateway mutual TLS change, tied to the preview it was read from',
    call: () => gatewaysApi.setMTLS(18, false, { revision: 'rev18' }),
    method: 'PUT',
    path: '/api/browser-gateways/18/mtls',
    sent: { mtls_enabled: false, revision: 'rev18' },
    answer: { body: gatewayMTLS },
    want: gatewayMTLS,
  },
  { name: 'resource delete', call: () => resourcesApi.remove('r'), method: 'DELETE', path: '/api/resources/r' },
  {
    name: 'disabled resources delete',
    call: () => resourcesApi.removeDisabled(['a']),
    method: 'POST',
    path: '/api/resources/bulk-delete-disabled',
    sent: { ids: ['a'] },
    answer: { body: { deleted: 1, ids: ['a'] } },
    want: { deleted: 1, ids: ['a'] },
  },
  {
    name: 'attach a middleware',
    call: () => resourcesApi.assignMiddleware('r', 'm', 150),
    method: 'POST',
    path: '/api/resources/r/middlewares',
    sent: { middleware_id: 'm', priority: 150 },
  },
  {
    name: 'detach a middleware',
    call: () => resourcesApi.removeMiddleware('r', 'm/1'),
    method: 'DELETE',
    path: '/api/resources/r/middlewares/m%2F1',
  },
  {
    name: 'external middlewares',
    call: () => resourcesApi.externalMiddlewares('r'),
    method: 'GET',
    path: '/api/resources/r/external-middlewares',
    answer: { body: null },
    want: [],
  },
  {
    name: 'add an external middleware',
    call: () => resourcesApi.assignExternal('r', 'crowdsec@file', 100, 'file'),
    method: 'POST',
    path: '/api/resources/r/external-middlewares',
    sent: { middleware_name: 'crowdsec@file', priority: 100, provider: 'file' },
  },
  {
    name: 'remove an external middleware',
    call: () => resourcesApi.removeExternal('r', 'crowdsec@file'),
    method: 'DELETE',
    path: '/api/resources/r/external-middlewares/crowdsec%40file',
  },
  {
    name: 'headers',
    call: () => resourcesApi.setHeaders('r', { 'X-A': '1' }),
    method: 'PUT',
    path: '/api/resources/r/config/headers',
    sent: { custom_headers: { 'X-A': '1' } },
  },
  {
    name: 'priority',
    call: () => resourcesApi.setPriority('r', 5),
    method: 'PUT',
    path: '/api/resources/r/config/priority',
    sent: { router_priority: 5 },
  },
  {
    name: 'resource mtls',
    call: () => resourcesApi.setMTLS('r', true),
    method: 'PUT',
    path: '/api/resources/r/config/mtls',
    sent: { mtls_enabled: true },
  },
  {
    name: 'resource mtls rules',
    call: () => resourcesApi.setMTLSWhitelist('r', whitelistInput),
    method: 'PUT',
    path: '/api/resources/r/config/mtlswhitelist',
    sent: whitelistInput,
  },
  {
    name: 'resource tls hardening',
    call: () => resourcesApi.setTLSHardening('r', false),
    method: 'PUT',
    path: '/api/resources/r/config/tls-hardening',
    sent: { enabled: false },
  },
  {
    name: 'resource secure headers',
    call: () => resourcesApi.setSecureHeaders('r', true),
    method: 'PUT',
    path: '/api/resources/r/config/secure-headers',
    sent: { enabled: true },
  },
  {
    name: 'middlewares',
    call: () => middlewaresApi.list(),
    method: 'GET',
    path: '/api/middlewares',
    answer: { body: null },
    want: [],
  },
  {
    name: 'middleware',
    call: () => middlewaresApi.get('m1'),
    method: 'GET',
    path: '/api/middlewares/m1',
    answer: { body: middleware },
    want: middleware,
  },
  {
    name: 'middleware create',
    call: () => middlewaresApi.create({ name: 'auth', type: 'basicAuth', config: {} }),
    method: 'POST',
    path: '/api/middlewares',
    sent: { name: 'auth', type: 'basicAuth', config: {} },
    answer: { body: { id: 'm1', name: 'auth' } },
    want: { id: 'm1', name: 'auth' },
  },
  {
    name: 'middleware update',
    call: () => middlewaresApi.update('m1', { name: 'auth', type: 'basicAuth', config: { users: [] } }),
    method: 'PUT',
    path: '/api/middlewares/m1',
    sent: { name: 'auth', type: 'basicAuth', config: { users: [] } },
  },
  { name: 'middleware delete', call: () => middlewaresApi.remove('m1'), method: 'DELETE', path: '/api/middlewares/m1' },
  {
    name: 'services',
    call: () => servicesApi.list(),
    method: 'GET',
    path: '/api/services',
    answer: { body: [makeService()] },
    want: [makeService()],
  },
  {
    name: 'service',
    call: () => servicesApi.get('s'),
    method: 'GET',
    path: '/api/services/s',
    answer: { body: makeService() },
  },
  {
    name: 'service create',
    call: () => servicesApi.create({ name: 'b', type: 'loadBalancer', config: {} }),
    method: 'POST',
    path: '/api/services',
    sent: { name: 'b', type: 'loadBalancer', config: {} },
    answer: { body: { id: 's1' } },
  },
  {
    name: 'service update',
    call: () => servicesApi.update('s1', { name: 'b', type: 'loadBalancer', config: {} }),
    method: 'PUT',
    path: '/api/services/s1',
    sent: { name: 'b', type: 'loadBalancer', config: {} },
  },
  { name: 'service delete', call: () => servicesApi.remove('s1'), method: 'DELETE', path: '/api/services/s1' },
  {
    name: 'service on a resource',
    call: () => servicesApi.forResource('r'),
    method: 'GET',
    path: '/api/resources/r/service',
    answer: { body: { resource_id: 'r', service: { id: 's1', name: 'b', type: 'loadBalancer', config: {} } } },
    want: { resource_id: 'r', service: { id: 's1', name: 'b', type: 'loadBalancer', config: {} } },
  },
  {
    name: 'no service on a resource',
    call: () => servicesApi.forResource('r'),
    method: 'GET',
    path: '/api/resources/r/service',
    answer: { status: 404, body: { message: 'Not found' } },
    want: null,
  },
  {
    name: 'use a service',
    call: () => servicesApi.assign('r', 's1'),
    method: 'POST',
    path: '/api/resources/r/service',
    sent: { service_id: 's1' },
  },
  {
    name: 'stop using a service',
    call: () => servicesApi.unassign('r'),
    method: 'DELETE',
    path: '/api/resources/r/service',
  },
  {
    name: 'plugins',
    call: () => pluginsApi.list(),
    method: 'GET',
    path: '/api/plugins',
    answer: { body: null },
    want: [],
  },
  {
    name: 'catalogue',
    call: () => pluginsApi.catalogue(),
    method: 'GET',
    path: '/api/plugins/catalogue',
    answer: { body: [makeCataloguePlugin()] },
    want: [makeCataloguePlugin()],
  },
  {
    name: 'install',
    call: () => pluginsApi.install('github.com/x/y', 'v1'),
    method: 'POST',
    path: '/api/plugins/install',
    sent: { moduleName: 'github.com/x/y', version: 'v1' },
    answer: { body: change },
    want: change,
  },
  {
    name: 'update',
    call: () => pluginsApi.update('github.com/x/y', 'v2', 'y', 'v1'),
    method: 'POST',
    path: '/api/plugins/install',
    sent: { moduleName: 'github.com/x/y', version: 'v2', pluginKey: 'y', fromVersion: 'v1' },
    answer: { body: change },
    want: change,
  },
  {
    name: 'uninstall',
    call: () => pluginsApi.remove('github.com/x/y'),
    method: 'DELETE',
    path: '/api/plugins/remove',
    sent: { moduleName: 'github.com/x/y' },
    answer: { body: change },
  },
  {
    name: 'config path',
    call: () => pluginsApi.configPath(),
    method: 'GET',
    path: '/api/plugins/configpath',
    answer: { body: { path: '/etc/traefik/traefik.yml', effectivePath: '/etc/traefik/traefik_config.yml', status: 'discovered' } },
    want: { path: '/etc/traefik/traefik.yml', effectivePath: '/etc/traefik/traefik_config.yml', status: 'discovered' },
  },
  {
    name: 'config path from an older server',
    call: () => pluginsApi.configPath(),
    method: 'GET',
    path: '/api/plugins/configpath',
    answer: { body: { path: '/etc/traefik/traefik.yml' } },
    want: { path: '/etc/traefik/traefik.yml' },
  },
  {
    name: 'plugin updates',
    call: () => pluginsApi.updates(),
    method: 'GET',
    path: '/api/plugins/updates',
    answer: {
      body: {
        checked: true,
        updates: [
          {
            name: 'badger',
            moduleName: 'github.com/fosrl/badger',
            displayName: 'Badger',
            catalogueId: 'p-badger',
            installedVersion: 'v1.8.0',
            latestVersion: 'v1.9.0',
          },
        ],
      },
    },
    want: {
      checked: true,
      updates: [
        {
          name: 'badger',
          moduleName: 'github.com/fosrl/badger',
          displayName: 'Badger',
          catalogueId: 'p-badger',
          installedVersion: 'v1.8.0',
          latestVersion: 'v1.9.0',
        },
      ],
    },
  },
  {
    name: 'plugin updates unchecked',
    call: () => pluginsApi.updates(),
    method: 'GET',
    path: '/api/plugins/updates',
    answer: { body: { checked: false, updates: null } },
    want: { checked: false, updates: [] },
  },
  {
    name: 'config path save',
    call: () => pluginsApi.setConfigPath('/x.yml'),
    method: 'PUT',
    path: '/api/plugins/configpath',
    sent: { path: '/x.yml' },
  },
  {
    name: 'security config',
    call: () => securityApi.config(),
    method: 'GET',
    path: '/api/security/config',
    answer: {
      body: {
        tls_hardening_enabled: false,
        secure_headers_enabled: true,
        post_quantum_only: false,
        secure_headers: {
          x_content_type_options: 'nosniff',
          x_frame_options: 'DENY',
          x_xss_protection: '',
          hsts: '',
          referrer_policy: '',
          csp: '',
          permissions_policy: '',
        },
      },
    },
  },
  {
    name: 'post-quantum on',
    call: () => securityApi.toggle('post-quantum-only', true),
    method: 'PUT',
    path: '/api/security/post-quantum-only/enable',
  },
  {
    name: 'secure headers off',
    call: () => securityApi.toggle('secure-headers', false),
    method: 'PUT',
    path: '/api/security/secure-headers/disable',
  },
  {
    name: 'secure headers save',
    call: () =>
      securityApi.setSecureHeaders({
        x_content_type_options: 'nosniff',
        x_frame_options: '',
        x_xss_protection: '',
        hsts: '',
        referrer_policy: '',
        csp: '',
        permissions_policy: '',
      }),
    method: 'PUT',
    path: '/api/security/secure-headers/config',
    sent: {
      x_content_type_options: 'nosniff',
      x_frame_options: '',
      x_xss_protection: '',
      hsts: '',
      referrer_policy: '',
      csp: '',
      permissions_policy: '',
    },
  },
  {
    name: 'mtls config',
    call: () => mtlsApi.config(),
    method: 'GET',
    path: '/api/mtls/config',
    answer: { body: { enabled: false, ca_subject: '', certs_base_path: '/certs', has_ca: false, client_count: 0 } },
  },
  { name: 'mtls on', call: () => mtlsApi.setEnabled(true), method: 'PUT', path: '/api/mtls/enable' },
  { name: 'mtls off', call: () => mtlsApi.setEnabled(false), method: 'PUT', path: '/api/mtls/disable' },
  {
    name: 'make a CA',
    call: () => mtlsApi.createCA({ common_name: 'CA', organization: '', country: '', validity_days: 10 }),
    method: 'POST',
    path: '/api/mtls/ca',
    sent: { common_name: 'CA', organization: '', country: '', validity_days: 10 },
  },
  { name: 'delete the CA', call: () => mtlsApi.deleteCA(), method: 'DELETE', path: '/api/mtls/ca' },
  {
    name: 'certs path',
    call: () => mtlsApi.setCertsPath('/certs'),
    method: 'PUT',
    path: '/api/mtls/config/path',
    sent: { certs_base_path: '/certs' },
  },
  {
    name: 'clients',
    call: () => mtlsApi.clients(),
    method: 'GET',
    path: '/api/mtls/clients',
    answer: { body: null },
    want: [],
  },
  {
    name: 'make a client',
    call: () => mtlsApi.createClient({ name: 'laptop', validity_days: 1, p12_password: 'pw', legacy_p12: false }),
    method: 'POST',
    path: '/api/mtls/clients',
    sent: { name: 'laptop', validity_days: 1, p12_password: 'pw', legacy_p12: false },
    answer: { body: client },
    want: client,
  },
  { name: 'revoke', call: () => mtlsApi.revokeClient('c1'), method: 'PUT', path: '/api/mtls/clients/c1/revoke' },
  { name: 'delete a client', call: () => mtlsApi.deleteClient('c1'), method: 'DELETE', path: '/api/mtls/clients/c1' },
  {
    name: 'plugin check',
    call: () => mtlsApi.pluginCheck(),
    method: 'GET',
    path: '/api/mtls/plugin/check',
    answer: { body: { installed: true, plugin_name: 'mtlswhitelist', version: 'v1' } },
  },
  {
    name: 'whitelist defaults',
    call: () => mtlsApi.whitelistDefaults(),
    method: 'GET',
    path: '/api/mtls/middleware/config',
    answer: { body: { rules: '[]', request_headers: '', reject_message: '', refresh_interval: 300 } },
  },
  {
    name: 'whitelist defaults save',
    call: () =>
      mtlsApi.setWhitelistDefaults({ rules: '[]', request_headers: '', reject_message: 'No', refresh_interval: 60 }),
    method: 'PUT',
    path: '/api/mtls/middleware/config',
    sent: { rules: '[]', request_headers: '', reject_message: 'No', refresh_interval: 60 },
  },
  {
    name: 'data sources',
    call: () => datasourceApi.list(),
    method: 'GET',
    path: '/api/datasource',
    answer: { body: { active_source: 'pangolin', sources: { pangolin: makeDataSource() }, provider_token_set: true } },
  },
  {
    name: 'use a data source',
    call: () => datasourceApi.setActive('traefik'),
    method: 'PUT',
    path: '/api/datasource/active',
    sent: { name: 'traefik' },
  },
  {
    name: 'save a data source',
    call: () =>
      datasourceApi.save('pangolin', {
        type: 'pangolin',
        url: 'http://p',
        basic_auth: { username: '', password: '' },
        bearer_token: '',
      }),
    method: 'PUT',
    path: '/api/datasource/pangolin',
    sent: { type: 'pangolin', url: 'http://p', basic_auth: { username: '', password: '' }, bearer_token: '' },
  },
  {
    name: 'a passing connection test',
    call: () => datasourceApi.test('pangolin'),
    method: 'POST',
    path: '/api/datasource/pangolin/test',
    answer: { body: { success: true, message: 'Connected' } },
    want: { success: true, message: 'Connected' },
  },
  {
    name: 'a failing connection test is an answer',
    call: () => datasourceApi.test('pangolin'),
    method: 'POST',
    path: '/api/datasource/pangolin/test',
    answer: { status: 400, body: { success: false, error: 'Connection refused' } },
    want: { success: false, error: 'Connection refused' },
  },
  {
    name: 'an unreachable source is an answer too',
    call: () => datasourceApi.test('pangolin'),
    method: 'POST',
    path: '/api/datasource/pangolin/test',
    answer: {
      status: 502,
      body: {
        code: 'upstream_unavailable',
        status: 502,
        message: 'Connection test failed: the data source refused the connection.',
        request_id: 'r1',
        success: false,
        name: 'pangolin',
        error: 'Connection test failed: the data source refused the connection.',
      },
    },
    want: { success: false, error: 'Connection test failed: the data source refused the connection.' },
  },
  {
    name: 'version',
    call: () => systemApi.version(),
    method: 'GET',
    path: '/api/version',
    answer: { body: { version: '5.0.0', commit: 'abc', built_at: '2026-12-12' } },
  },
  {
    name: 'proxy status',
    call: () => systemApi.proxyStatus(),
    method: 'GET',
    path: '/api/traefik-config/status',
    answer: { body: { status: 'ok', message: '', warnings: [], pangolin_mtls: [] } },
  },
  {
    name: 'traefik overview',
    call: () => traefikApi.overview(),
    method: 'GET',
    path: '/api/traefik/overview',
    answer: { body: { http: section, tcp: section, udp: section } },
  },
  {
    name: 'traefik version',
    call: () => traefikApi.version(),
    method: 'GET',
    path: '/api/traefik/version',
    answer: { body: { version: '3.8.2' } },
  },
  {
    name: 'traefik routers',
    call: () => traefikApi.routers(),
    method: 'GET',
    path: '/api/traefik/routers',
    answer: { body: null },
    want: [],
  },
  {
    name: 'traefik services',
    call: () => traefikApi.services(),
    method: 'GET',
    path: '/api/traefik/services',
    answer: { body: [{ name: 's@file', provider: 'file' }] },
  },
  {
    name: 'traefik middlewares',
    call: () => traefikApi.middlewares(),
    method: 'GET',
    path: '/api/traefik/middlewares',
    answer: { body: [{ name: 'm@file', provider: 'file', status: 'enabled' }] },
  },
  {
    name: 'traefik entry points',
    call: () => traefikApi.entrypoints(),
    method: 'GET',
    path: '/api/traefik/entrypoints',
    answer: { body: [{ name: 'websecure', address: ':443' }] },
  },
  {
    name: 'plugin list with one',
    call: () => pluginsApi.list(),
    method: 'GET',
    path: '/api/plugins',
    answer: { body: [makePlugin()] },
    want: [makePlugin()],
  },
]

describe('every endpoint', () => {
  it.each(cases)('$name', async ({ call, method, path, sent, answer, want = expect.anything() }) => {
    const server = fakeServer({ [`${method} ${path}`]: answer ?? { body: { message: 'ok' } } })
    const result = await call()
    expect(server.calls).toEqual([{ method, path, body: sent }])
    expect(result).toEqual(want)
  })

  it('passes on a failure other than 404 when reading a resource service', async () => {
    fakeServer({ 'GET /api/resources/r/service': { status: 500, body: { message: 'Broken' } } })
    await expect(servicesApi.forResource('r')).rejects.toThrow('Broken')
  })
})
