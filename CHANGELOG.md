# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [5.0.0] - 2026-12-11

### Changed

- Builds target Go 1.27 with `GOTOOLCHAIN=local`, replacing Go 1.24 and the pinned toolchain directive.
- Continuous integration runs tests, lint and build on Go 1.27.5 instead of Go 1.22.
- SQLite is served by a single pure-Go driver, so the binary is static and the image needs no C toolchain or glibc.
- Every direct dependency is on its latest release, which clears the outstanding security advisories (#116).
- The built web UI is served by an in-repo handler rather than a third-party one, so an unknown path under `/api` always answers with JSON while every other unknown path serves the application and a deep link survives a reload.
- The data-source connection test answers with an explicit `success` flag in both the pass and fail bodies, so a client reports the outcome from the payload rather than from transport state (#110).
- Linting is pinned by a committed `.golangci.yml`, so what is enforced no longer changes when the tool's defaults do.
- `ENABLE_FILE_CONFIG` is read once at startup and passed to the file generator, so one place decides whether `resource-overrides.yml` has a live writer.

### Removed

- Around a thousand lines of unreachable code: duplicate database accessors, two sets of transaction helpers, a parallel cleanup manager, the generator's abandoned router and service builders, and unused identifier helpers. Nothing on the Traefik configuration contract was touched.

- The `docs/` directory and the Next.js documentation site it built are gone; the README carries the quick start and the environment-variable reference, and maintainer documentation lives in a private repository.

### Fixed

- Reads that feed a decision now fail closed. A truncated read of the external middleware assignments used to emit routers with middlewares missing, and a truncated read of the active resource list used to leave resources active that the data source no longer mentions; both now report the failure, and the proxy serves its last good configuration rather than a weakened one.
- Testing a data source now probes it exactly the way real traffic reaches it. The API carried its own copy of the test, which had drifted from the one the rest of the service uses: it probed Traefik at a different endpoint and through a separate HTTP client, so a test could pass while traffic failed.
- A resource with a custom service assigned is reachable again. Its router was pointed at the service by name while the service's own definition was left out of the configuration, so Traefik dropped the router and the resource went offline.
- `ACTIVE_DATA_SOURCE` now reaches the component that owns the setting. It was read at startup and never consulted, so a deployment that set it ran against whichever source `config.json` named. Leaving it unset keeps the choice made in the UI.
- The database is opened with write-ahead logging and a busy timeout actually in effect on every pooled connection; a build without CGO previously fell back to a rollback journal and no timeout, turning lock contention into errors instead of waits.

- The `services` test package compiles again, so `go test ./...` reports its coverage and `golangci-lint` reports its findings instead of a single typecheck error.
- The resource watcher's start/stop test synchronises on the watcher's own upstream request rather than on a fixed delay, so it no longer passes or fails by timing.

### Security

- Static file serving resolves every request path against the UI directory and refuses anything outside it, symlink targets included.

### Migration

Upgrading from 4.x:

- **Back up the database before first start.** Copy the file at `DB_PATH` (default `/data/middleware.db`) somewhere outside the container. The 5.0.0 schema migration runs automatically on first start and takes its own backup alongside the database file, but an independent copy is the only thing that survives a lost volume.
- **Local builds use pnpm.** `npm` is no longer used for the UI. Install pnpm 10 or later, or enable corepack, then run `pnpm install` in `ui/`.
- **The SQLite driver is pure Go and CGO is disabled throughout the build.** The image no longer needs glibc or a C toolchain. No action is required, but a custom build pipeline that enabled CGO should stop doing so.
- **The `docs/` directory is gone**, along with the hosted documentation site it built. The README now carries the quick start and the environment-variable reference; maintainer documentation lives in a private repository.
- **The image tag for this release line is `dev-refactor`** until `5.0.0` is tagged.

[5.0.0]: https://github.com/hhftechnology/middleware-manager/compare/v4.5.0...v5.0.0
