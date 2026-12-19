import { makeDataSource, makePlugin, makeResource, makeService } from './fixtures'
import type { Route } from './server'

const counts = { total: 2, warnings: 0, errors: 0 }
const section = { routers: counts, services: counts, middlewares: counts }

export const secureHeaders = {
  x_content_type_options: 'nosniff',
  x_frame_options: 'SAMEORIGIN',
  x_xss_protection: '1; mode=block',
  hsts: 'max-age=31536000',
  referrer_policy: 'strict-origin-when-cross-origin',
  csp: '',
  permissions_policy: '',
}

/**
 * A server with a little of everything, so a screen test only overrides what
 * it is about: two resources, one middleware attached to the first, one
 * service, one plugin, Pangolin as the data source and mutual TLS not set up.
 */
export function baseRoutes(): Record<string, Route> {
  const resources = [
    makeResource({ middlewares: 'm1:Auth:200' }),
    makeResource({ id: 'app2-router', pangolin_router_id: 'app2-router', host: 'app2.example.test' }),
  ]
  return {
    'GET /api/resources?status=active': { body: resources },
    'GET /api/resources?status=all': { body: resources },
    'GET /api/resources?status=disabled': { body: [] },
    'GET /api/resources/app1-router': { body: resources[0] },
    'GET /api/resources/app2-router': { body: resources[1] },
    'GET /api/resources/app1-router/external-middlewares': { body: [] },
    'GET /api/resources/app1-router/service': { status: 404, body: { message: 'Not found' } },
    'GET /api/middlewares': { body: [{ id: 'm1', name: 'Auth', type: 'basicAuth', config: { users: [] } }] },
    'GET /api/middlewares/m1': { body: { id: 'm1', name: 'Auth', type: 'basicAuth', config: { users: [] } } },
    'GET /api/services': { body: [makeService()] },
    'GET /api/services/svc-1': { body: makeService() },
    'GET /api/plugins': { body: [makePlugin({ usageCount: 1, usedBy: ['m1'] })] },
    'GET /api/plugins/catalogue': { body: [] },
    'GET /api/plugins/configpath': { body: { path: '/etc/traefik/traefik.yml', status: 'found' } },
    'GET /api/plugins/updates': { body: { checked: true, updates: [] } },
    'GET /api/traefik/overview': { body: { http: section, tcp: section, udp: section, providers: ['file', 'http'] } },
    'GET /api/traefik/version': { body: { version: '3.8.2', codename: 'x' } },
    'GET /api/traefik/routers': {
      body: [{ name: 'app1@http', provider: 'http', status: 'enabled', rule: 'Host(`app1.example.test`)' }],
    },
    'GET /api/traefik/services': { body: [{ name: 'app1@http', provider: 'http', status: 'enabled' }] },
    'GET /api/traefik/middlewares': { body: [{ name: 'crowdsec@file', provider: 'file', status: 'enabled' }] },
    'GET /api/traefik/entrypoints': { body: [{ name: 'websecure', address: ':443' }] },
    'GET /api/datasource': {
      body: { active_source: 'pangolin', sources: { pangolin: makeDataSource() }, provider_token_set: false },
    },
    'GET /api/traefik-config/status': { body: { status: 'ok', message: 'Serving', warnings: [], pangolin_mtls: [] } },
    'GET /api/security/config': {
      body: {
        tls_hardening_enabled: false,
        secure_headers_enabled: true,
        post_quantum_only: false,
        secure_headers: secureHeaders,
      },
    },
    'GET /api/mtls/config': {
      body: { enabled: false, ca_subject: '', certs_base_path: '/certs', has_ca: false, client_count: 0 },
    },
    'GET /api/mtls/clients': { body: [] },
    'GET /api/mtls/revocation': {
      body: { state: 'enforced', message: 'Traefik refuses every revoked certificate.', middlewares: 1, failing: [], pending: [] },
    },
    'GET /api/mtls/plugin/check': { body: { installed: true, plugin_name: 'mtlswhitelist', version: 'v0.0.4' } },
    'GET /api/mtls/middleware/config': {
      body: { rules: '', request_headers: '', reject_message: 'Access denied', refresh_interval: 300 },
    },
    'GET /api/version': { body: { version: '5.0.0', commit: 'abc1234', built_at: '2026-12-12T00:00:00Z' } },
  }
}
