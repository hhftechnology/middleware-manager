import type { JsonObject } from './json'

export interface TypeInfo {
  label: string
  description: string
  /** A starting configuration that Traefik accepts as it is. */
  example: JsonObject
}

/**
 * Every middleware type the server accepts (api/handlers/common.go), with a
 * working starting configuration. The examples are the ones the live test
 * stack runs against Traefik v3.2, v3.6 and v3.8.
 */
export const MIDDLEWARE_TYPES = {
  basicAuth: {
    label: 'Basic auth',
    description: 'Asks for a user name and password. Store passwords as htpasswd hashes.',
    example: { users: ['user:$apr1$hash'] },
  },
  digestAuth: {
    label: 'Digest auth',
    description: 'Asks for a user name and password with HTTP digest authentication.',
    example: { users: ['user:realm:hash'] },
  },
  forwardAuth: {
    label: 'Forward auth',
    description: 'Lets an outside service, such as Authelia or Authentik, decide each request.',
    example: { address: 'http://auth:9091/api/authz/forward-auth', trustForwardHeader: true },
  },
  ipAllowList: {
    label: 'IP allow list',
    description: 'Lets in only the listed addresses and ranges.',
    example: { sourceRange: ['192.168.0.0/16'] },
  },
  rateLimit: {
    label: 'Rate limit',
    description: 'Limits how many requests each client can make.',
    example: { average: 100, period: '1m', burst: 50 },
  },
  headers: {
    label: 'Headers',
    description: 'Adds or removes request and response headers, including security headers.',
    example: { customResponseHeaders: { 'X-Frame-Options': 'SAMEORIGIN' } },
  },
  stripPrefix: {
    label: 'Strip prefix',
    description: 'Removes a path prefix before the request reaches the service.',
    example: { prefixes: ['/api'] },
  },
  stripPrefixRegex: {
    label: 'Strip prefix by pattern',
    description: 'Removes a path prefix that matches a regular expression.',
    example: { regex: ['/v[0-9]+'] },
  },
  addPrefix: {
    label: 'Add prefix',
    description: 'Adds a path prefix before the request reaches the service.',
    example: { prefix: '/api' },
  },
  redirectRegex: {
    label: 'Redirect by pattern',
    description: 'Redirects addresses that match a regular expression.',
    example: { regex: '^https://www\\.(.*)', replacement: 'https://$1', permanent: true },
  },
  redirectScheme: {
    label: 'Redirect scheme',
    description: 'Redirects to another scheme, usually from HTTP to HTTPS.',
    example: { scheme: 'https', permanent: true },
  },
  replacePath: {
    label: 'Replace path',
    description: 'Replaces the whole path before the request reaches the service.',
    example: { path: '/' },
  },
  replacePathRegex: {
    label: 'Replace path by pattern',
    description: 'Rewrites the path with a regular expression.',
    example: { regex: '^/old/(.*)', replacement: '/new/$1' },
  },
  chain: {
    label: 'Chain',
    description: 'Runs several middlewares in order as one.',
    example: { middlewares: [] },
  },
  plugin: {
    label: 'Plugin',
    description: 'Uses an installed Traefik plugin. The top key is the plugin name.',
    example: { 'plugin-name': {} },
  },
  buffering: {
    label: 'Buffering',
    description: 'Limits the size of request and response bodies.',
    example: { maxRequestBodyBytes: 10485760 },
  },
  circuitBreaker: {
    label: 'Circuit breaker',
    description: 'Stops sending traffic to a struggling service until it recovers.',
    example: { expression: 'NetworkErrorRatio() > 0.30' },
  },
  compress: {
    label: 'Compress',
    description: 'Compresses responses for clients that accept it.',
    example: {},
  },
  contentType: {
    label: 'Content type',
    description: 'Lets Traefik guess a missing Content-Type header.',
    example: {},
  },
  errors: {
    label: 'Error pages',
    description: 'Shows pages from another service for chosen status codes.',
    example: { status: ['500-599'], service: 'error-pages@file', query: '/{status}.html' },
  },
  grpcWeb: {
    label: 'gRPC web',
    description: 'Lets browsers call gRPC services.',
    example: { allowOrigins: ['*'] },
  },
  inFlightReq: {
    label: 'In-flight requests',
    description: 'Limits how many requests run at the same time.',
    example: { amount: 10 },
  },
  passTLSClientCert: {
    label: 'Pass client certificate',
    description: 'Passes the client certificate to the service in a header.',
    example: { pem: true },
  },
  retry: {
    label: 'Retry',
    description: 'Retries a failed request a set number of times.',
    example: { attempts: 3, initialInterval: '100ms' },
  },
} as const satisfies Record<string, TypeInfo>

export type MiddlewareType = keyof typeof MIDDLEWARE_TYPES

export function isMiddlewareType(value: string): value is MiddlewareType {
  return Object.hasOwn(MIDDLEWARE_TYPES, value)
}

/** A readable name for a type, falling back to the raw value for one this UI does not know. */
export function middlewareTypeLabel(value: string): string {
  return isMiddlewareType(value) ? MIDDLEWARE_TYPES[value].label : value
}
