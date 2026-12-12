# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [5.0.0] - 2026-12-11

### Added

- `/ready` reports whether the database answers and the active data source is reachable, naming each check, and returns 503 when one fails. `/health` now answers only whether the process is alive, so a locked database or an unreachable upstream no longer gets a working container restarted.
- `/api/version` reports the running release, commit, build time and Go version.

### Changed

- Builds target Go 1.27 with `GOTOOLCHAIN=local`, replacing Go 1.24 and the pinned toolchain directive.
- Continuous integration runs tests, lint and build on Go 1.27.5 instead of Go 1.22.
- SQLite is served by a single pure-Go driver, so the binary is static and the image needs no C toolchain or glibc.
- Every direct dependency is on its latest release, which clears the outstanding security advisories (#116).
- The built web UI is served by an in-repo handler rather than a third-party one, so an unknown path under `/api` always answers with JSON while every other unknown path serves the application and a deep link survives a reload.
- The data-source connection test answers with an explicit `success` flag in both the pass and fail bodies, so a client reports the outcome from the payload rather than from transport state (#110).
- Every response carries `X-Content-Type-Options`, `X-Frame-Options`, `Referrer-Policy`, `Cross-Origin-Opener-Policy`, `Cross-Origin-Resource-Policy` and a content security policy written for the bundled UI, with no `unsafe-eval` and nothing loaded from a CDN.
- Request bodies are capped at 1 MiB, or 8 MiB for the endpoints that carry certificate material or an import, and request headers at 64 KiB.
- Every request carries an `X-Request-ID`, taken from the caller when it is usable and generated otherwise, echoed on the response and written into the log line.
- Linting is pinned by a committed `.golangci.yml`, so what is enforced no longer changes when the tool's defaults do.
- `ENABLE_FILE_CONFIG` is read once at startup and passed to the file generator, so one place decides whether `resource-overrides.yml` has a live writer.

### Removed

- Around a thousand lines of unreachable code: duplicate database accessors, two sets of transaction helpers, a parallel cleanup manager, the generator's abandoned router and service builders, and unused identifier helpers. Nothing on the Traefik configuration contract was touched.

- The `docs/` directory and the Next.js documentation site it built are gone; the README carries the quick start and the environment-variable reference, and maintainer documentation lives in a private repository.

### Fixed

- A field the upstream sends is served back whether or not this release has a model for it. Normalising a router's field order rebuilt it from the fields this service knows, so `observability`, `ruleSyntax` and anything a newer Traefik or Pangolin adds were dropped on the way through, a router written as `tls: true` lost its TLS entirely, and a certificate's `domains` list lost every entry because only plain strings were read where Traefik sends objects. Unknown fields now pass through unchanged, including a value whose shape differs from the one expected, and a fuzz target holds the property.
- Middleware chains built in the UI now reach Traefik intact. A middleware was written out under its display name, so a key with spaces and capitals declared something no reference could resolve, and a chain's members were left out of the configuration entirely because only the middleware assigned to the resource was written. Middlewares are now keyed by their id, sanitised to the characters Traefik accepts, every reference inside a chain is rewritten to match, and an assigned chain is served together with the middlewares it references. A reference carrying a provider suffix such as `chain-internal@file` is left as it stands (#93).
- The file writer and the configuration endpoint name a middleware the same way, so a deployment that uses both does not see one name in the file and another in the API response.
- Standalone Traefik deployments are served again. With the Traefik data source active, the configuration endpoint fetched Pangolin anyway and answered 500 for every poll when Pangolin was not part of the deployment, leaving Traefik's HTTP provider in a retry loop. The base configuration now follows the active data source: Pangolin's when Pangolin is active, and empty when Traefik is, so the response carries this service's own middlewares, services and TLS options for a router to reference as `name@http` (#107).
- Router priority no longer changes between reads. The router a resource's overrides were applied to was whichever one a map walk happened to reach first, so the same input could produce a different middleware chain on each configuration fetch; candidates are now ranked by entry point, then by rule specificity, then by name (#113).
- Reads that feed a decision now fail closed. A truncated read of the external middleware assignments used to emit routers with middlewares missing, and a truncated read of the active resource list used to leave resources active that the data source no longer mentions; both now report the failure, and the proxy serves its last good configuration rather than a weakened one.
- Testing a data source now probes it exactly the way real traffic reaches it. The API carried its own copy of the test, which had drifted from the one the rest of the service uses: it probed Traefik at a different endpoint and through a separate HTTP client, so a test could pass while traffic failed.
- A resource with a custom service assigned is reachable again. Its router was pointed at the service by name while the service's own definition was left out of the configuration, so Traefik dropped the router and the resource went offline.
- `ACTIVE_DATA_SOURCE` now reaches the component that owns the setting. It was read at startup and never consulted, so a deployment that set it ran against whichever source `config.json` named. Leaving it unset keeps the choice made in the UI.
- The database is opened with write-ahead logging and a busy timeout actually in effect on every pooled connection; a build without CGO previously fell back to a rollback journal and no timeout, turning lock contention into errors instead of waits.

- The `services` test package compiles again, so `go test ./...` reports its coverage and `golangci-lint` reports its findings instead of a single typecheck error.
- The resource watcher's start/stop test synchronises on the watcher's own upstream request rather than on a fixed delay, so it no longer passes or fails by timing.

### Security

- The Traefik static configuration path can no longer be pointed anywhere on the filesystem. The endpoint that sets it accepted any absolute path from an unauthenticated request body, and the service then wrote YAML to it, so anyone who could reach the port could have the process overwrite any file it had permission to write. A path is now accepted only if it names a `.yml`, `.yaml` or `.toml` file inside the directory the operator configured, symlinks resolved, and the write itself checks again.
- Cross-origin credentials can no longer be combined with a wildcard origin. With `ALLOW_CORS=true` and no `CORS_ORIGIN`, any origin may call the API but credentials are refused; with `CORS_ORIGIN` set, only those origins are allowed and credentials go with them. A literal `*` in `CORS_ORIGIN` is ignored rather than treated as a named origin.
- A request id supplied by a caller is filtered and truncated before it is echoed or logged, so it cannot inject a header or split a log line.

- Static file serving resolves every request path against the UI directory and refuses anything outside it, symlink targets included.

### Migration

Upgrading from 4.x:

- **Back up the database before first start.** Copy the file at `DB_PATH` (default `/data/middleware.db`) somewhere outside the container. The 5.0.0 schema migration runs automatically on first start and takes its own backup alongside the database file, but an independent copy is the only thing that survives a lost volume.
- **Local builds use pnpm.** `npm` is no longer used for the UI. Install pnpm 10 or later, or enable corepack, then run `pnpm install` in `ui/`.
- **The SQLite driver is pure Go and CGO is disabled throughout the build.** The image no longer needs glibc or a C toolchain. No action is required, but a custom build pipeline that enabled CGO should stop doing so.
- **The `docs/` directory is gone**, along with the hosted documentation site it built. The README now carries the quick start and the environment-variable reference; maintainer documentation lives in a private repository.
- **The image tag for this release line is `dev-refactor`** until `5.0.0` is tagged.

[5.0.0]: https://github.com/hhftechnology/middleware-manager/compare/v4.5.0...v5.0.0
