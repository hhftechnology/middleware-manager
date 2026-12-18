# Security Policy

## Supported versions

| Version | Supported |
|---------|-----------|
| 5.1.x   | Yes       |
| 5.0.x   | No        |
| 4.x     | No        |

## Reporting a vulnerability

Report vulnerabilities privately through GitHub's advisory form:
<https://github.com/hhftechnology/middleware-manager/security/advisories/new>

Please do not open a public issue for a vulnerability. Include the affected
version, a description of the issue, and the steps needed to reproduce it. You
will get an acknowledgement within seven days.

## Security posture of 5.1.0

**Set `ADMIN_TOKEN`.** With it, the web UI asks for the token and the API
answers only a request that carries it as `Authorization: Bearer <token>` or
brings the session cookie a sign-in sets. The cookie is HttpOnly and
SameSite=Strict, is signed with a key that lives only in the running process,
and lasts 12 hours. The token must be at least 16 characters and differ from
`PROVIDER_TOKEN`.

Two endpoints never ask for `ADMIN_TOKEN`: `/api/traefik-config` and
`/api/v1/traefik-config`, which Traefik's HTTP provider reads. `PROVIDER_TOKEN`
guards them instead. It is optional: without it, those two endpoints answer any
request that reaches the port, so set it, or keep the port private, whenever
the configuration they serve should stay private. The health checks, the
version and signing in are open too.

**Without `ADMIN_TOKEN` the admin API and the web UI are unauthenticated**, and
anyone who can reach the port can read and change every middleware, service and
router override the instance manages. Creating, renewing or revoking
certificates, and downloading a client certificate, are then refused, so an
open port cannot hand out a certificate Traefik accepts.

Wrong tokens are counted per client address: after five, each try waits twice
as long as the last, from a second up to a minute, and is answered with 429.
Successful sign-ins are logged with the address. Behind a reverse proxy, list
it in `TRUSTED_PROXIES` so each client is counted on its own; the client is
read from the right of `X-Forwarded-For`, past the proxies listed, and the
header is ignored on a connection from any other address. Each proxy listed
must append the address it received the request from to `X-Forwarded-For`, as
Traefik and nginx's `$proxy_add_x_forwarded_for` do. A proxy that forwards the
header unchanged lets a client name any address and so pick its own count, so
do not list it.

Deleting the certificate authority removes its trust files from every
certificates folder it used. A file is removed only when its name is one this
service writes and it holds one of the deleted authority's certificates, or a
revocation list that authority signed. A trust bundle written by another
installation can be removed if the bundle contains one of the deleted
authority's certificates. Each installation must have its own writable
certificates folder; sharing one is unsupported because concurrent installs
can replace files during cleanup. Before deleting an authority, confirm no
other deployment still depends on its trust bundles. A folder outside `MTLS_CERTS_ROOT` is never touched; the delete
names it, and its files must be removed by hand. Files inside the root that
could not be removed stay listed on the Mutual TLS tab, where **Remove
leftover files** tries them again against the deleted authority's own
certificates and never touches the current one.

The service listens on `127.0.0.1` unless `LISTEN_ADDR` says otherwise; the
Docker image sets `0.0.0.0` so its published port works.

There is one admin role: the token opens everything. Per-user accounts are
tracked in issue #115.

Deploy accordingly:

- Publish port `3456` on `127.0.0.1` only, as the shipped `docker-compose.yml`
  does, and reach it through an SSH tunnel, for example
  `ssh -L 3456:127.0.0.1:3456 you@host`, then open `http://localhost:3456`.
  A VPN client cannot reach a port published on `127.0.0.1`. To use a VPN,
  publish the port on the host's VPN address instead, such as
  `"10.8.0.1:3456:3456"` for WireGuard or the host's `100.x` address for
  Tailscale, so only VPN peers reach it. Traefik reads its configuration over
  the Docker network and does not need the published port.
  Do not publish the port to the public internet, and do not expose it through
  a Traefik router without putting an authentication middleware in front of it.
- Keep it on a trusted network segment, or behind a VPN, an identity-aware proxy
  or an SSO forward-auth middleware.
- Treat anyone with network access to the port as an administrator of your
  Traefik configuration.
- Data source credentials (basic auth or a bearer token) are sent only over
  HTTPS, or over plain HTTP to loopback, a private address, `localhost` or a
  single-label name such as the Docker service name `traefik:8080`. Use HTTPS
  whenever this service reaches Traefik or Pangolin over a network you do not
  control.
- A data source on a loopback, link-local or metadata address is refused at
  the moment of connecting, redirects included, unless
  `ALLOW_LOCAL_DATA_SOURCES` is on. Through a proxy, the request's own
  destination is checked before it is sent; a name this host cannot resolve
  is left to the proxy.
- Client `.p12` passwords must be at least 12 characters. The root
  authority's key is not kept once it has signed the intermediate. To change
  the key passphrase, set the old one in `MTLS_CA_KEY_PASSPHRASE_PREVIOUS_FILE`
  and remove it only once the log says the keys were re-encrypted. If they
  could not all be re-encrypted, keep it set and restart to try again: the
  keys left still open only with the old passphrase.

**Rolling back below 5.1.0 turns revocation off.** Older releases do not
publish the revoked serial numbers, so Traefik accepts a revoked client
certificate again as soon as it loads an older release's configuration. Before
rolling back, make sure revoked clients cannot reach the protected routes.
Rolling the certificate authority over and ending the overlap removes trust in
every certificate the replaced authority signed, so it covers only
certificates revoked before the rollover; a certificate revoked from the
authority in use is accepted again. Roll over only when that authority has no
revoked certificates, or turn mutual TLS off for those routes and close them
by other means. When you upgrade again after an older release replaced the
authority, 5.1.0 drops the root and replaced authority it kept from before. With more than one Traefik, name each one's static
configuration file on its data source, so the Mutual TLS tab can tell whether
every instance runs HHF Technology's build of the plugin.

What 5.1.0 does harden, so that exposure is survivable rather than catastrophic:

- CORS stays disabled unless `ALLOW_CORS=true`, and credentialed CORS is never
  combined with a wildcard origin.
- Security headers on every response: `X-Content-Type-Options`,
  `X-Frame-Options`, `Referrer-Policy`, `Content-Security-Policy` and
  `Cross-Origin-Opener-Policy`.
- Request bodies and headers are size-capped.
- Every path, query and body parameter is validated before it reaches the
  database or the filesystem.
- Filesystem writes are confined to their configured root by a containment
  check.
- Data-source URLs are checked against an SSRF guard, and responses and
  redirects are capped.
- Credentials, API keys and certificate material are redacted from logs, and
  secret fields are write-only in the API.
