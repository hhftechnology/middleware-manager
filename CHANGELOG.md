# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [5.0.0] - 2026-12-11

### Added

- `/ready` reports whether the database answers and the active data source is reachable, naming each check, and returns 503 when one fails. `/health` now answers only whether the process is alive, so a locked database or an unreachable upstream no longer gets a working container restarted.
- `/api/version` reports the running release, commit, build time and Go version.

- A data source can carry a bearer token. Pangolin requires one on `/api/v1/traefik-config` whenever its own `traefik.config_token` is set and answers 401 without it, so a self-hosted deployment behind that setting can now be read. The token, and basic-auth credentials, are applied by one code path shared by the configuration endpoint, the resource and service watchers and the connection test.
- `/api/version` reports the commit and build time the binary was stamped with, which the Makefile, the container build and CI now set.
- `ALLOW_LOCAL_DATA_SOURCES` allows a data source to point at a loopback, link-local or metadata address. It is off by default and is needed only by a deployment where Traefik or Pangolin is reached over the host network.
- `MTLS_CERTS_ROOT` names the directory mTLS certificate files may be written under. It defaults to `/etc/traefik`, which holds the default certificates path `/etc/traefik/certs`.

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
- Every error response has one shape: a stable string `code` such as `not_found` or `upstream_unavailable`, the HTTP `status`, a message written for a person, and the `request_id` of the request that failed. The `details` field is gone and `code` is no longer a repeat of the status number.
- A request body that exceeds the server's cap is answered 413 with `payload_too_large`, whichever endpoint it was sent to, rather than 400 with a decoding error.
- Every path parameter is checked before it reaches a query, the filesystem or an upstream request: an identifier may hold letters, digits, `.`, `_`, `-` and the `@` of a provider suffix, and nothing else, up to 128 characters. A value outside that is refused with a message naming the parameter and never quoting the value.
- `page` and `page_size` are refused when they cannot be read instead of being ignored, so `?page=abc` no longer answers as `?page=1` and `?page_size=5000` no longer answers quietly with 100 rows. The maximum page size is still 100.
- The `status` and `source_type` filters on the resource and service lists accept only their own values, so a typo says so rather than filtering every row out and answering with an empty list.
- A data source other than `pangolin` or `traefik` is refused before it is looked up. The set is closed, so an empty or unknown name now answers 404 on both the update and the connection-test endpoints.
- Logging is structured and goes through one handler. Every line carries a timestamp, a level and named fields, including the lines written with the standard library's logger, and a failure that stops startup is reported at error level rather than alongside ordinary output.
- `LOG_LEVEL` is read. It was documented and never consulted, so a deployment that set `warn` or `debug` saw no difference; `debug`, `info`, `warn` and `error` now take effect, `DEBUG=true` still means debug whatever it says, and an unrecognised value is reported instead of being treated as `info` in silence.
- A failed request is logged with its request id, method, path, status, duration and client address, so the line can be matched to the error body the caller holds.
- Shutdown has one owner and one order. The listener stops accepting and the requests already in flight are given fifteen seconds, then each background loop is stopped and waited for, and only then is the database closed.
- One place decides whether an upstream's certificate is verified, so `skip_tls_verify` now applies to every data source rather than only to Traefik, and a line is logged once when verification is off.
- One cap applies to every response this service reads from an upstream: 10 MiB, down from the 50 MiB some reads allowed, and a response over it is reported as too large instead of being truncated and then reported as a parse error.
- Every outbound request carries a deadline, including the two startup probes that had only a client timeout: the Traefik address discovery and the note about Traefik being reachable while another source is active.
- The seven per-resource configuration updates share one prologue (allowlisted id, body, a resource that exists and is not disabled) and one write, and each database call carries the request's context, so a client that goes away stops its query.
- The duplicate check's call to Traefik is bounded by the request as well as by its own ten seconds.

### Removed

- Around a thousand lines of unreachable code: duplicate database accessors, two sets of transaction helpers, a parallel cleanup manager, the generator's abandoned router and service builders, unused identifier helpers, a service schema step that looked for a file no release has shipped, and a second creation of the external middleware table. Nothing on the Traefik configuration contract was touched.

- The `docs/` directory and the Next.js documentation site it built are gone; the README carries the quick start and the environment-variable reference, and maintainer documentation lives in a private repository.

### Fixed

- A field the upstream sends is served back whether or not this release has a model for it. Normalising a router's field order rebuilt it from the fields this service knows, so `observability`, `ruleSyntax` and anything a newer Traefik or Pangolin adds were dropped on the way through, a router written as `tls: true` lost its TLS entirely, and a certificate's `domains` list lost every entry because only plain strings were read where Traefik sends objects. Unknown fields now pass through unchanged, including a value whose shape differs from the one expected, and a fuzz target holds the property.
- Middleware chains built in the UI now reach Traefik intact. A middleware was written out under its display name, so a key with spaces and capitals declared something no reference could resolve, and a chain's members were left out of the configuration entirely because only the middleware assigned to the resource was written. Middlewares are now keyed by their id, sanitised to the characters Traefik accepts, every reference inside a chain is rewritten to match, and an assigned chain is served together with the middlewares it references. A reference carrying a provider suffix such as `chain-internal@file` is left as it stands (#93).
- The file writer and the configuration endpoint name a middleware the same way, so a deployment that uses both does not see one name in the file and another in the API response.
- Standalone Traefik deployments are served again. With the Traefik data source active, the configuration endpoint fetched Pangolin anyway and answered 500 for every poll when Pangolin was not part of the deployment, leaving Traefik's HTTP provider in a retry loop. The base configuration now follows the active data source: Pangolin's when Pangolin is active, and empty when Traefik is, so the response carries this service's own middlewares, services and TLS options for a router to reference as `name@http` (#107).
- The database is copied aside before a release's migrations touch it, once per release, and a copy that cannot be taken stops the service from starting rather than letting an irreversible migration run. The copy is made with `VACUUM INTO`, so it is a consistent single file even though the database runs in write-ahead-logging mode, where copying the file alone can miss everything committed since the last checkpoint.
- Saving a data source no longer waits on the upstream. Every update ran a five-second connection test whose result was then ignored, so a slow or absent upstream made the request hang for no benefit. Testing a data source is still its own endpoint.
- Router priority no longer changes between reads. The router a resource's overrides were applied to was whichever one a map walk happened to reach first, so the same input could produce a different middleware chain on each configuration fetch; candidates are now ranked by entry point, then by rule specificity, then by name (#113).
- Reads that feed a decision now fail closed. A truncated read of the external middleware assignments used to emit routers with middlewares missing, and a truncated read of the active resource list used to leave resources active that the data source no longer mentions; both now report the failure, and the proxy serves its last good configuration rather than a weakened one.
- Testing a data source now probes it exactly the way real traffic reaches it. The API carried its own copy of the test, which had drifted from the one the rest of the service uses: it probed Traefik at a different endpoint and through a separate HTTP client, so a test could pass while traffic failed.
- A resource with a custom service assigned is reachable again. Its router was pointed at the service by name while the service's own definition was left out of the configuration, so Traefik dropped the router and the resource went offline.
- `ACTIVE_DATA_SOURCE` now reaches the component that owns the setting. It was read at startup and never consulted, so a deployment that set it ran against whichever source `config.json` named. Leaving it unset keeps the choice made in the UI.
- The database is opened with write-ahead logging and a busy timeout actually in effect on every pooled connection; a build without CGO previously fell back to a rollback journal and no timeout, turning lock contention into errors instead of waits.

- The `services` test package compiles again, so `go test ./...` reports its coverage and `golangci-lint` reports its findings instead of a single typecheck error.
- The resource watcher's start/stop test synchronises on the watcher's own upstream request rather than on a fixed delay, so it no longer passes or fails by timing.
- Stopping the service no longer cuts a background pass short. The resource watcher, the service watcher and the file generator each signalled their loop and returned immediately, so the process could close the database while a pass was still fetching from the data source and writing to it, and the generator could leave a half-written configuration file behind. Each now waits for the pass it is in, up to twenty seconds, and reports the task by name if it does not come back.
- Two parts of the process no longer answer the same signal. The API server installed its own handler for SIGTERM while the entrypoint installed another, so a shutdown ran twice and the order the watchers, the generator and the database were stopped in depended on which won.
- Stopping a watcher twice at once can no longer panic. The service watcher tested a flag and then closed its channel, which closes the same channel twice if two goroutines arrive together.
- Turning secure headers on or off for a resource that does not exist answers 404. It used to answer 200 having changed nothing, so the screen showed a setting that was never stored.
- A client certificate bundle downloads under its own name whatever that name contains. The name went into the `Content-Disposition` header unquoted, so one with a quote or a semicolon in it produced a header browsers could not read or read as a different filename; it is now encoded as the header format requires.
- A resource keeps its custom service when the startup cleanup merges duplicate services. The cleanup deleted every assignment that pointed at the copy it removed, so a service chosen in the UI was silently dropped on the next start; the assignment now moves to the copy that stays.
- The startup cleanup keeps the same copy of a duplicate service or resource on every start. When two copies were equally good, the one kept was whichever the database happened to return first; it is now the one whose id sorts first.
- A database transaction that runs past its time limit is rolled back. The caller was told it had timed out while the work carried on in the background and could still commit afterwards; the limit is now on the transaction itself.
- A transaction whose caller gives up just before it commits now reports the caller's reason. Nothing was committed, but depending on timing the error said only that the transaction had already ended.
- An upgrade from an older database stops with the reason when a schema step fails, instead of starting with columns missing. Copying each resource's id into the new `pangolin_router_id` column could fail with only a warning, after which the column existed but was never filled, so existing resources were no longer recognised. The column and its contents are now added together or not at all, and the copy taken before migrating is left in place.
- The plugin list falls back to the local static configuration when Traefik cannot be reached. A failed read of Traefik's middlewares was reported as an empty list, which said no plugin was in use and kept the fallback from running.
- The service watcher disables the services Pangolin no longer has when Pangolin answers with none. It stopped at an empty list and left every one of them active, where the resource watcher disables its resources.
- A Traefik response that keys its entries by name is read in name order, so the lists built from it are the same on every read.
- When both critical Traefik endpoints fail, the error names them in the same order every time.
- A delete or unassign that finds nothing to remove no longer locks the database. The handler answered 404 with its transaction still open, which held the write lock until the process stopped, so every later write waited five seconds and failed. Deleting a middleware or resource that does not exist, removing a middleware, external middleware or service a resource does not have, and a bulk delete with nothing disabled each did this; every transaction in the API is now rolled back on any way out that does not commit.
- The twelve service tests that were skipped run again, and the service tests that waited on a fixed delay now wait on the event itself.

### Security

- A data source's credentials are write-only. The API returned the stored basic-auth password, obscured with bullet characters in one response and in full in another, and echoed back whatever a caller sent, so an upstream credential was readable by anyone who could reach the unauthenticated port. The API now answers with `password_set` and `bearer_token_set` flags and never the values, strips credentials written into a URL, and an update that carries no secret keeps the stored one rather than clearing it.
- A data source address is checked before this service calls it. The endpoints that set and test one accepted any URL from an unauthenticated request body and then issued a request to it from inside the network this service runs in, which reaches the host's own services and, on a cloud instance, the metadata endpoint that hands out credentials. Only `http` and `https` are accepted, credentials in the URL are refused, and loopback, link-local, unspecified and metadata addresses are refused unless `ALLOW_LOCAL_DATA_SOURCES=true`. Private ranges stay allowed, because a data source on the same container network is the ordinary case. The reason for a refusal is logged rather than returned, so the response does not map the network.
- The Traefik static configuration path can no longer be pointed anywhere on the filesystem. The endpoint that sets it accepted any absolute path from an unauthenticated request body, and the service then wrote YAML to it, so anyone who could reach the port could have the process overwrite any file it had permission to write. A path is now accepted only if it names a `.yml`, `.yaml` or `.toml` file inside the directory the operator configured, symlinks resolved, and the write itself checks again.
- Cross-origin credentials can no longer be combined with a wildcard origin. With `ALLOW_CORS=true` and no `CORS_ORIGIN`, any origin may call the API but credentials are refused; with `CORS_ORIGIN` set, only those origins are allowed and credentials go with them. A literal `*` in `CORS_ORIGIN` is ignored rather than treated as a named origin.
- A request id supplied by a caller is filtered and truncated before it is echoed or logged, so it cannot inject a header or split a log line.
- An error response no longer carries the text of the error behind it. The configuration endpoint answered an unauthenticated caller with the upstream's address and the transport failure verbatim, its status endpoint did the same inside a 200 body, `/ready` reported the database's and the data source's own errors, and every handler that could not decode a body answered with Go's decoding error, naming internal types. All of it now goes to the log with the request id the response carries, and the body carries a stable code and a fixed message.
- Credentials are stripped from log lines by the handler rather than by each call site. A data source's address is logged in several places and may carry user information; a configuration struct printed with `%+v` carried a bearer token; certificate material read from the database could reach a line whole. The handler now replaces a URL's user information, a `Bearer`, `Basic` or `Token` credential, a field named after a secret, and anything holding a PEM header, whichever logger wrote it.
- The middleware duplicate check no longer passes the Traefik connection error to the browser. The warning carried the upstream's address and the network error in full; it now says only that the check could not run, and the reason goes to the log.
- The mTLS certificates path can no longer be pointed anywhere on the filesystem. It arrived in an unauthenticated request body and was later used to create directories and write the CA certificate, so anyone who could reach the port could have the process write wherever it had permission to. A path is now accepted only inside `MTLS_CERTS_ROOT`, symlinks resolved, and creating a CA and enabling mTLS check the stored path again before writing, so a path saved by an earlier version is not trusted either.
- Removing a plugin no longer tells the caller where the static configuration file lives. When the file was missing, the 404 carried its full path on the server; the path now goes to the log.
- The Traefik data source no longer tries other addresses when the configured one fails. The resource and service fetchers fell back to `traefik:8080`, `localhost:8080`, `127.0.0.1:8080` and `host.docker.internal:8080`, which went around the data source address check and could serve data from a Traefik the settings did not name.

- Static file serving resolves every request path against the UI directory and refuses anything outside it, symlink targets included.

### Migration

Upgrading from 4.x:

- **Back up the database before first start.** Copy the file at `DB_PATH` (default `/data/middleware.db`) somewhere outside the container. The 5.0.0 schema migration runs automatically on first start and takes its own copy beside the database as `middleware.db.backup-5.0.0-<timestamp>`, but an independent copy is the only thing that survives a lost volume.
- **Local builds use pnpm.** `npm` is no longer used for the UI. Install pnpm 10 or later, or enable corepack, then run `pnpm install` in `ui/`.
- **The SQLite driver is pure Go and CGO is disabled throughout the build.** The image no longer needs glibc or a C toolchain. No action is required, but a custom build pipeline that enabled CGO should stop doing so.
- **The `docs/` directory is gone**, along with the hosted documentation site it built. The README now carries the quick start and the environment-variable reference; maintainer documentation lives in a private repository.
- **The image tag for this release line is `dev-refactor`** until `5.0.0` is tagged.
- **The API no longer returns a data source's basic-auth password.** A client that reads a data source, edits it and sends it back no longer carries the password with it; the stored one is kept. The shipped UI's data-source form therefore shows an empty password field where it used to show bullet characters, and leaving it empty keeps the existing credential.
- **A data source may no longer point at `localhost`, `127.0.0.1` or another loopback or link-local address** unless `ALLOW_LOCAL_DATA_SOURCES=true` is set. A deployment that reaches Traefik over the host network needs that variable; one where Traefik and Pangolin are other containers does not.
- **The mTLS certificates path must sit inside `MTLS_CERTS_ROOT`** (default `/etc/traefik`). A deployment that keeps its certificates elsewhere should set that variable to the directory that holds them; until it does, creating a CA or enabling mTLS answers 400 and writes nothing. The path the API stores and returns is now the cleaned, absolute one.
- **The Traefik view endpoints answer 502 when Traefik cannot be reached.** `/api/traefik/overview`, `version`, `entrypoints`, `routers`, `services`, `middlewares` and `data` answered 500 with code `internal_error`; they now answer 502 with `upstream_unavailable`, as the configuration endpoint already did. A client that treated any non-2xx answer as a failure needs no change.
- **The Traefik data source no longer falls back to built-in addresses.** A deployment whose Traefik URL is wrong but that worked through `traefik:8080`, `localhost:8080`, `127.0.0.1:8080` or `host.docker.internal:8080` now reports Traefik as unreachable. Set the Traefik URL to the address that works; an address on this host also needs `ALLOW_LOCAL_DATA_SOURCES=true`.
- **The error response body has changed.** `code` is now a stable string rather than the status number, `status` carries the number, `details` is gone, and `request_id` names the log line that holds the reason. A client that displayed `details` should show `message` and quote `request_id` in a report. The success bodies of every endpoint are unchanged, the configuration endpoint included.

[5.0.0]: https://github.com/hhftechnology/middleware-manager/compare/v4.5.0...v5.0.0
