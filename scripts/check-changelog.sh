#!/usr/bin/env bash
# Validates CHANGELOG.md against the rules in the release specification:
# top version is the one internal/buildinfo/buildinfo.go declares, dates are ISO, headings come from the allowed set, no
# section is empty, compare links resolve to a definition, and no AI or
# co-author strings appear.
set -euo pipefail

CHANGELOG="${1:-CHANGELOG.md}"
EXPECTED_TOP_VERSION="${EXPECTED_TOP_VERSION:-$(sed -nE 's/^var Version = "([0-9]+\.[0-9]+\.[0-9]+)"$/\1/p' internal/buildinfo/buildinfo.go | head -1)}"
fail=0

err() { printf 'check-changelog: %s\n' "$1" >&2; fail=1; }

[ -f "$CHANGELOG" ] || { err "$CHANGELOG not found"; exit 1; }

# --- top version ------------------------------------------------------------
top_version="$(grep -m1 -oE '^## \[[0-9]+\.[0-9]+\.[0-9]+\]' "$CHANGELOG" | tr -d '#[] ' || true)"
if [ -z "$top_version" ]; then
	err "no version heading of the form '## [X.Y.Z]' found"
elif [ "$top_version" != "$EXPECTED_TOP_VERSION" ]; then
	err "top version is '$top_version', expected '$EXPECTED_TOP_VERSION'"
fi

# --- release heading shape and ISO dates ------------------------------------
while IFS= read -r heading; do
	if ! printf '%s' "$heading" | grep -qE '^## \[[0-9]+\.[0-9]+\.[0-9]+\] - [0-9]{4}-[0-9]{2}-[0-9]{2}$'; then
		err "release heading is not '## [X.Y.Z] - YYYY-MM-DD': $heading"
		continue
	fi
	date_part="${heading##* - }"
	if ! date -u -d "$date_part" '+%Y-%m-%d' >/dev/null 2>&1; then
		err "not a real calendar date: $date_part"
	fi
done < <(grep -E '^## \[' "$CHANGELOG" || true)

# --- allowed section headings, in order, never empty ------------------------
# Order is checked within each release block, so each release is independent.
allowed='Added Changed Deprecated Removed Fixed Security Migration'
rank_of() {
	local want="$1" i=0 a
	for a in $allowed; do i=$((i+1)); [ "$a" = "$want" ] && { printf '%s' "$i"; return 0; }; done
	printf '0'
}

order=0
prev_heading=''
while IFS=: read -r lineno line; do
	case "$line" in
	'## ['*)
		# New release block: ordering restarts.
		order=0
		prev_heading=''
		continue
		;;
	esac

	name="${line##*# }"
	if ! printf '%s\n' $allowed | grep -qx "$name"; then
		err "line $lineno: '$name' is not an allowed section (allowed: $allowed)"
		continue
	fi

	rank="$(rank_of "$name")"
	if [ -n "$prev_heading" ] && [ "$rank" -le "$order" ]; then
		err "line $lineno: section '$name' is out of order (after '$prev_heading')"
	fi
	order="$rank"
	prev_heading="$name"

	# A section must have at least one non-blank line before the next heading.
	body="$(awk -v start="$lineno" 'NR>start { if ($0 ~ /^#/) exit; if (length($0)) print }' "$CHANGELOG")"
	[ -n "$body" ] || err "line $lineno: section '$name' is empty"
done < <(grep -nE '^(### |## \[)' "$CHANGELOG" || true)

# --- every reference-style link is defined ----------------------------------
while IFS= read -r ref; do
	grep -qE "^\[$ref\]: " "$CHANGELOG" || err "link reference [$ref] has no definition"
done < <(grep -oE '^\[[0-9]+\.[0-9]+\.[0-9]+\]' "$CHANGELOG" | tr -d '[]' | sort -u || true)

while IFS= read -r version; do
	grep -qE "^\[$version\]: https://github.com/" "$CHANGELOG" \
		|| err "version $version has no compare link definition"
done < <(grep -oE '^## \[[0-9]+\.[0-9]+\.[0-9]+\]' "$CHANGELOG" | tr -d '#[] ' || true)

# --- no AI or co-author strings ---------------------------------------------
if grep -inE 'co-authored-by|generated with|claude|copilot|chatgpt|cursor|openai|anthropic' "$CHANGELOG" >/dev/null; then
	err "AI or co-author string found:"
	grep -inE 'co-authored-by|generated with|claude|copilot|chatgpt|cursor|openai|anthropic' "$CHANGELOG" >&2
fi

# --- no commit hashes, no filler -------------------------------------------
# A commit hash is a hex-only run of 7+ characters that contains a digit; the
# digit requirement keeps ordinary words such as "effaced" from matching.
if grep -noE '\b[0-9a-f]{7,40}\b' "$CHANGELOG" | grep -E ':[0-9a-f]*[0-9][0-9a-f]*$' >/dev/null; then
	err "entry looks like it contains a commit hash:"
	grep -noE '\b[0-9a-f]{7,40}\b' "$CHANGELOG" | grep -E ':[0-9a-f]*[0-9][0-9a-f]*$' >&2
fi
if grep -inE 'various (fixes|changes|improvements)|misc(ellaneous)? fixes' "$CHANGELOG" >/dev/null; then
	err "non-specific entry ('various fixes' and similar are not allowed)"
fi

if [ "$fail" -eq 0 ]; then
	printf 'check-changelog: %s is valid (top version %s)\n' "$CHANGELOG" "$top_version"
fi
exit "$fail"
