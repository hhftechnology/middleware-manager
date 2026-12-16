#!/usr/bin/env bash
# Checks statement coverage per package in a Go coverage profile.
# Core packages (services, api/handlers) need 95 percent; every other package
# needs 80 percent. A package below its floor fails the check and is named.
# Every package of the module with Go files must be in the profile, so a
# profile that is empty, holds only its header or leaves a package out fails
# instead of passing on what it does hold.
set -euo pipefail

PROFILE="${1:-coverage.out}"
CORE_MIN="${CORE_MIN:-95}"
OTHER_MIN="${OTHER_MIN:-80}"
MODULE="$(go list -m)"
CORE_PACKAGES="services api/handlers"

[ -f "$PROFILE" ] || { printf 'check-coverage: %s not found, run make test first\n' "$PROFILE" >&2; exit 1; }
EXPECTED="$(go list -f '{{if .GoFiles}}{{.ImportPath}}{{end}}' ./... | sed "s#^$MODULE/##; s#^$MODULE\$#.#" | tr '\n' ' ')"
[ -n "${EXPECTED// /}" ] || { printf 'check-coverage: go list found no packages\n' >&2; exit 1; }

awk -v module="$MODULE/" -v expected="$EXPECTED" -v core="$CORE_PACKAGES" -v core_min="$CORE_MIN" -v other_min="$OTHER_MIN" '
BEGIN { n = split(core, list, " "); for (i = 1; i <= n; i++) isCore[list[i]] = 1 }
NR == 1 { next }
{
	split($1, loc, ":"); file = loc[1]
	pkg = file; sub(/\/[^\/]*$/, "", pkg)
	if (index(pkg, module) == 1) pkg = substr(pkg, length(module) + 1)
	else if (pkg == substr(module, 1, length(module) - 1)) pkg = "."
	key = $1
	if (!(key in seen)) { seen[key] = 1; total[pkg] += $2; if ($3 > 0) { covered[pkg] += $2; hit[key] = 1 } }
	else if ($3 > 0 && !(key in hit)) { covered[pkg] += $2; hit[key] = 1 }
}
END {
	fail = 0
	if (NR < 2) { printf "FAIL the profile holds no coverage lines\n"; exit 1 }
	n = split(expected, want, " ")
	for (i = 1; i <= n; i++) if (!(want[i] in total)) { printf "FAIL missing from the profile: %s\n", want[i]; fail = 1 }
	for (pkg in total) {
		pct = total[pkg] ? 100 * covered[pkg] / total[pkg] : 100
		min = (pkg in isCore) ? core_min : other_min
		status = (pct + 1e-9 >= min) ? "ok  " : "FAIL"
		if (status == "FAIL") fail = 1
		printf "%s %6.1f%% (floor %d%%) %s\n", status, pct, min, pkg | "sort -k5"
	}
	close("sort -k5")
	exit fail
}' "$PROFILE" || { printf 'check-coverage: a package is missing or below its coverage floor\n' >&2; exit 1; }
