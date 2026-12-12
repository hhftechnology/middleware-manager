# Middleware Manager 5.0.0 decisions

Decisions taken while finishing 5.0.0, with the tests that hold each one.
The stage list is in [PLAN.md](PLAN.md).

## Pangolin's configuration is never changed

Pangolin's own Traefik configuration, its mutual TLS above all, is served
as Pangolin sends it. Only an override set on a resource in this service
changes anything, and even then Pangolin's objects are never replaced.

- With no override set, `/api/v1/traefik-config` serves the same objects
  and values Pangolin serves. Sections the proxy does not model (TLS
  stores and certificates, TCP middlewares, servers transports, unknown
  top-level keys) pass through untouched.
- A router whose TLS options Pangolin chose keeps them. This service's
  mutual TLS and hardened TLS are skipped for that router with a
  `pangolin_mtls` warning, so Pangolin's client-certificate check still
  decides who gets in.
- This service's TLS options carry an `mm-` prefix (`mm-mtls-verify`,
  `mm-tls-hardened`) and are declared only when a router uses them.
- A middleware, service or TLS option whose name Pangolin already uses is
  skipped with a warning and not attached.
- A router without TLS is not given a TLS block, and a router's priority
  changes only when the operator chose one.
- `/api/traefik-config/status` lists every skipped override with the
  resource, router, code and reason.

Held by `TestConfigProxyServesPangolinUnchangedWithoutOverrides`, a golden
test over a captured Pangolin 1.28.3 configuration with its mTLS on
(`services/testdata/pangolin-traefik-config.json`),
`TestConfigProxyPassesUnmodelledSectionsThrough`,
`TestConfigProxyLeavesPangolinMTLSInPlace`,
`TestConfigProxyNeverReplacesAnUpstreamObject` and
`TestConfigProxyAppliesTLSOnlyWhereTheUpstreamChoseNone`. Commit 32482f2.

## Standalone Traefik mode is finished in 5.1

Standalone mode (#107) is in 5.0.0 behind a hard switch: with
`active_data_source=traefik` the configuration is built from the Traefik
API and Pangolin is never called. It cannot affect a Pangolin install.
It is marked partial in the CHANGELOG. TCP router copies and some edge
cases are finished in 5.1.

Held by `TestGetMergedConfigStandaloneTraefik`,
`TestRunStandaloneWithPangolinDown` and the standalone tests in
`services/config_proxy_standalone_test.go`.

## Authentication is out of 5.0.0

Optional authentication for the admin API and UI (#115) is not part of
5.0.0. The issue stays open. What landed instead is hardening that makes
an unexposed port safer: security headers, body caps, input validation,
an SSRF guard on data-source tests, write-only secrets and redaction. The
README rewrite states that the port must never be published.

## Coverage gates

`api/handlers` and `services` are held at 90 percent and every other
package at 80 percent. Measured on this branch:

| Package | Coverage |
|---------|----------|
| root | 80.0 |
| api | 95.3 |
| api/errors | 100.0 |
| api/handlers | 91.0 |
| app | 88.3 |
| config | 84.2 |
| database | 81.8 |
| internal/buildinfo | 94.7 |
| internal/httpjson | 97.6 |
| internal/logging | 100.0 |
| internal/testutil | 84.2 |
| internal/testutil/fakeupstream | 83.3 |
| internal/testutil/fakeupstream/cmd/fakeupstream | 80.6 |
| models | 84.5 |
| services | 91.5 |
| util | 94.3 |

## Pull requests #114, #112 and #108

- #114 (router priority for hosts with several targets): ported with
  its tests. The selector ranks candidates and iterates in sorted order.
- #112 (TLS domains returned to Traefik): the same fix was already in
  `mapToOrderedTLS`. `TestMapToOrderedTLSKeepsEveryDomainShape` covers
  domain objects, strings, typed lists, mixed lists and empty values.
- #108 (standalone Traefik source): carried over as a different design
  with its tests ported. Each running Traefik router a resource changes
  is copied as `<router>-auth` with every field kept and references
  qualified with their original provider. Its two documentation notes
  were not carried, since `docs/` was removed.

## Live test stack

A local stack runs Pangolin 1.28.3, Traefik v3.6, this service and two
test applications. `scenarios.py` runs 30 checks against it, including:

- Pangolin mTLS on with no overrides: the served configuration equals
  Pangolin's, and Pangolin's client-certificate check still decides.
- This service's mTLS on a second application through the
  `mtlswhitelist` plugin v0.4.2 loaded locally.
- The shipped MCP security chain assigned to a router: the router stays
  enabled and every member is served.
- One active resource per router on a shared host.
- Pangolin down and back, data-source switching and restarts.

Last run: 30 passed, 0 failed. An earlier run on the same stack also
upgraded a v4.5.0 database to this branch.

## Pending checks

- Post-quantum key exchange (`X25519MLKEM768`) in `curvePreferences`, for
  TLS options this service creates only, opt-in, never on Pangolin's.
  Depends on the Traefik and Go versions in use.
- README: deployment methods and screenshots of the nine screens, after
  the screenshots are approved.
- Plugin and middleware templates checked against their latest published
  versions and schemas. Known drift: the built-in catalogue has 28
  templates and `config/templates.yaml` has 32, and the README mounts a
  host directory over `/app/config`, which hides the image's
  `templates.yaml`. Service templates name example services such as
  `service1@file`.

## Issue and pull request sweep

Every open issue and pull request, every one closed since v4.5.0
(2026-03-24), and every TODO or FIXME in the code.

### Defects

| Item | Verdict | Where |
|------|---------|-------|
| #113 router priority flaps | Covered and fixed further | Proxy: `TestFindMatchingRouterIsDeterministic`, `TestFindMatchingRouterRanking`, `TestApplyResourceOverridesSkipsAnAmbiguousHost`, `TestGetMergedConfigIsByteIdentical`. Watcher: each router on a shared host keeps its own resource, 43460c7, `TestResourceWatcherKeepsOneResourcePerRouter` |
| #110 successful connection shown as an error | Backend covered, UI half open | The test endpoint always sends `success`; `TestDataSourceHandler_TestDataSourceConnection` checks it on pass and fail. The new UI needs its own test when the Settings screen is built |
| #93 chains reference names, not IDs | Covered and fixed further | `TestConfigProxyWritesChainsByObjectName`, `TestConfigGeneratorWritesChainsByObjectName`. The shipped chain templates pointed at the file provider and disabled the router in API mode; fixed in 0003a9a, with stored unedited rows repaired at start, `TestTemplateChainsReferenceTheirOwnSet`, `TestLoadDefaultTemplatesRepairsShippedChains` |
| #107 standalone Traefik returns 500 | Partial, finished in 5.1 | See above |
| #85, #102, PR #104 servers transports dropped | Covered | `TestConfigProxyPreservesServersTransports`, the pass-through and golden tests |
| Fetch failure from Pangolin with no cached config | Covered | `TestGetMergedConfigServesTheLastConfigWhenPangolinFails` |

### Pull requests

| Item | Verdict |
|------|---------|
| #114, #112, #108 | Covered as described above |
| #116 npm advisories | The documentation site is removed, and the new UI's dependency set audits clean. Closed by the UI dependency refresh |
| #4 Authelia address in templates | Already in `templates.yaml` and the built-in catalogue. Reviewed with the template check |
| #117 issue mirror workflow | CI change, not application code. Not in 5.0.0 |
| #109 documentation update | Closed, `docs/` is removed |
| #98 list filtering | Closed before v4.5.0 |

### Feature requests, not in scope

- #115 optional authentication.

### Code

No TODO or FIXME remains in committed code.

### Known limits

- A chain member typed by hand with an `@file` suffix, while the file
  provider is off, still makes Traefik drop the router. The name may
  belong to another provider, so it is left as written.
