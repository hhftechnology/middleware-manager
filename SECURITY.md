# Security Policy

## Supported versions

| Version | Supported |
|---------|-----------|
| 5.0.x   | Yes       |
| 4.x     | No        |

## Reporting a vulnerability

Report vulnerabilities privately through GitHub's advisory form:
<https://github.com/hhftechnology/middleware-manager/security/advisories/new>

Please do not open a public issue for a vulnerability. Include the affected
version, a description of the issue, and the steps needed to reproduce it. You
will get an acknowledgement within seven days.

## Security posture of 5.0.0

**Middleware Manager 5.0.0 has no authentication.** The admin API and the web UI
are both unauthenticated, and anyone who can reach the port can read and change
every middleware, service, router override and certificate the instance manages.
Optional authentication is tracked in issue #115 and is deliberately out of
scope for this release.

Deploy accordingly:

- Bind the service to a private interface. Do not publish port `3456` to the
  public internet, and do not expose it through a Traefik router without putting
  an authentication middleware in front of it.
- Keep it on a trusted network segment, or behind a VPN, an identity-aware proxy
  or an SSO forward-auth middleware.
- Treat anyone with network access to the port as an administrator of your
  Traefik configuration.

What 5.0.0 does harden, so that exposure is survivable rather than catastrophic:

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
