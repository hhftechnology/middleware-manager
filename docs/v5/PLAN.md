# Middleware Manager 5.0.0 plan

Status of every stage of the 5.0.0 release plan. Decisions behind each
stage are in [DECISIONS.md](DECISIONS.md).

Work happens on the `v5-finish` branch. It is merged into `dev-refactor`
only when every stage below is finished and every check passes; the
maintainer merges `dev-refactor` into `main`.

| Stage | Scope | Status |
|-------|-------|--------|
| A | Private maintainer repository: PRDs, ADRs, architecture, runbooks, agents manifest | Blocked. The repository does not exist yet and must be created by the maintainer |
| 0 | Unblock the test suite, Go 1.27 toolchain, delete `docs/`, add CHANGELOG, SECURITY, `.dockerignore` | Done |
| 1 | Dead-code program: one pure-Go SQLite driver, in-repo static handler, single owner for the file config, unreachable code removed | Done |
| 2 | net/http port, security headers, body caps, input validation, SSRF guard, redaction, slog, timeouts, graceful shutdown, `/health` `/ready` `/api/version`, files under 400 lines | Done |
| 3 | Pangolin parser aligned to current Pangolin, unknown pass-through, defects #113 #107 #93 #110 | Done for the backend. #107 is partial and finished in 5.1. #110 has its UI half in Stage 6 |
| 4 | Backend tests: table-driven, `-race`, fuzz targets, benchmarks, fake upstream, integration test, coverage gates | Done |
| 4b | Regression tests, issue comments, CHANGELOG, PR into `main` | Comments posted and #109 closed. The PR into `main` waits until Stages 5 to 7 are done |
| 5 | UI foundation: pnpm, React 19, Vite 8, Tailwind 4, vendored design system | Started. Design system vendored in the working tree, not committed |
| 6 | Nine UI screens | Not started |
| 7 | UI unit tests and end-to-end suite, screenshots of the nine screens in light and dark | Not started |
| 8 | Release plumbing: image, CI, release automation, README rewrite | Optional for 5.0.0 |

## Work added after the plan

| Item | Status |
|------|--------|
| Never change Pangolin's own configuration, mTLS above all | Done, with a golden test and a live run |
| Ticked issues #113, #110, #93 re-checked against every comment | Done. Two new fixes: one resource per router on a shared host (#113) and the shipped chain templates (#93) |
| Sweep of open issues and PRs, and everything closed since v4.5.0 | Done. Verdicts in DECISIONS.md |
| Post-quantum key exchange for mTLS options this service creates | Not started |
| Plugin and middleware templates checked against their published versions | Not started |
| README headline, deployment methods and screenshots | Waits for Stages 6 and 7, and for approval of the screenshots |

## Checks every commit passes

- `gofmt -l .` prints nothing
- `go vet ./...`
- `make lint` (golangci-lint, staticcheck U1000)
- `go test -race -count=1 ./...`
- `scripts/check-changelog.sh`
- Coverage: 90 percent for `api/handlers` and `services`, 80 percent for every other package
