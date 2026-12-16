#!/usr/bin/env bash
# Checks the release numbering in .github/scripts/next-version.sh without a
# repository or GitHub: each case gives the existing tags, the version the
# source declares, the bump and the labels, and the number it must print.
set -euo pipefail

script=.github/scripts/next-version.sh
work=$(mktemp -d)
trap 'rm -r "$work"' EXIT
fail=0

check() {
  local name=$1 tags=$2 declared=$3 bump=$4 labels=$5 want=$6 got
  printf 'var Version = "%s"\n' "$declared" >"$work/buildinfo.go"
  got=$(TAGS="$tags" SOURCE_FILE="$work/buildinfo.go" BUMP="$bump" LABELS="$labels" DRY_RUN=true \
    "$script" | tail -1)
  if [[ "$got" == "$want" ]]; then
    printf 'ok    %s: %s\n' "$name" "$got"
  else
    printf 'FAIL  %s: got %s, want %s\n' "$name" "$got" "$want"
    fail=1
  fi
}

v4=$'v4.0.0\nv4.1.0\nv4.1.2\nv4.5.0\nv4.10.0-rc1'
v5=$'v4.5.0\nv5.0.0'
check "the first 5.x release comes from the source" "$v4" 5.0.0 '' '[]' v5.0.0
check "a label does not lower the declared release" "$v4" 5.0.0 '' '["release:patch"]' v5.0.0
check "after 5.0.0, a merge raises the minor number" "$v5" 5.0.0 '' '[]' v5.1.0
check "a patch label raises the patch number" "$v5" 5.0.0 '' '["release:patch"]' v5.0.1
check "a major label raises the major number" "$v5" 5.0.0 '' '["release:major", "docs"]' v6.0.0
check "a chosen bump wins over a label" "$v5" 5.0.0 patch '["release:major"]' v5.0.1
check "a source behind the tags is ignored" $'v5.2.0' 5.0.0 '' '[]' v5.3.0
check "versions sort as numbers, not text" $'v5.9.0\nv5.10.0' 5.0.0 '' '[]' v5.11.0
check "a source one step ahead gives the same release" "$v5" 5.1.0 '' '[]' v5.1.0
check "a major label wins over a lower source" "$v5" 5.1.0 '' '["release:major"]' v6.0.0
check "a chosen major wins over a lower source" "$v5" 5.1.0 major '[]' v6.0.0
check "a patch label does not undercut the source" "$v5" 5.1.0 '' '["release:patch"]' v5.1.0
check "no tags at all" '' 1.0.0 '' '[]' v1.0.0

exit "$fail"
