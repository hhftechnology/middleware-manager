#!/usr/bin/env bash
# Starts an image and checks that /api/version reports the commit and build
# time it was built with (WANT_COMMIT and WANT_BUILT), and the release number
# when one was stamped (WANT_VERSION), so a published image can always be
# traced to its source.
set -euo pipefail

IMAGE="${1:?usage: check-image-version.sh IMAGE}"
: "${WANT_COMMIT:?set WANT_COMMIT}"
: "${WANT_BUILT:?set WANT_BUILT}"
PORT="${CHECK_PORT:-34560}"

name="mm-version-check-$$"
docker run -d --name "$name" -p "127.0.0.1:${PORT}:3456" "$IMAGE" >/dev/null
trap 'docker rm -f "$name" >/dev/null 2>&1 || true' EXIT

answer=""
for _ in $(seq 1 30); do
	if answer="$(curl -fsS "http://127.0.0.1:${PORT}/api/version" 2>/dev/null)"; then
		break
	fi
	answer=""
	sleep 1
done
if [ -z "$answer" ]; then
	printf 'check-image-version: /api/version did not answer within 30 seconds\n' >&2
	docker logs "$name" >&2 || true
	exit 1
fi
printf '/api/version: %s\n' "$answer"

commit="$(printf '%s' "$answer" | jq -r .commit)"
built="$(printf '%s' "$answer" | jq -r .built_at)"
version="$(printf '%s' "$answer" | jq -r .version)"
fail=0
if [ -n "${WANT_VERSION:-}" ] && [ "$version" != "$WANT_VERSION" ]; then
	printf 'check-image-version: version is %s, want %s\n' "$version" "$WANT_VERSION" >&2
	fail=1
fi
if [ "$commit" != "$WANT_COMMIT" ]; then
	printf 'check-image-version: commit is %s, want %s\n' "$commit" "$WANT_COMMIT" >&2
	fail=1
fi
if [ "$built" != "$WANT_BUILT" ]; then
	printf 'check-image-version: built_at is %s, want %s\n' "$built" "$WANT_BUILT" >&2
	fail=1
fi
exit "$fail"
