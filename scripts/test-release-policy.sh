#!/usr/bin/env bash
# Exercise the publisher's decision points with local registry and release records.
set -euo pipefail
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
export STATE=$tmp PATH="$tmp:$PATH"
export GITHUB_REPOSITORY=oamm/alauda GITHUB_REF_NAME=v1.2.9
export GITHUB_SHA=0123456789012345678901234567890123456789
export GITHUB_OUTPUT="$tmp/output"
CORE_IMAGE="$GITHUB_REPOSITORY@sha256:$(printf '%064d' 1)"
IMAGE_ID="sha256:$(printf '%064d' 2)"
export CORE_IMAGE IMAGE_ID
cat > "$tmp/gh" <<'GH'
#!/usr/bin/env bash
set -eu
case "$1" in
    api) cat "$STATE/versions"; test ! -f "$STATE/api-failed" ;;
    release) printf '%s\n' "- Source commit: $GITHUB_SHA" "- Verified Core image: $CORE_IMAGE" ;;
    *) exit 2 ;;
esac
GH
cat > "$tmp/docker" <<'DOCKER'
#!/usr/bin/env bash
set -eu
case "$1" in
    pull)
        ref=$3
        [[ $ref == "$CORE_IMAGE" || -f "$STATE/${ref##*:}" ]] && exit 0
        if [[ -f "$STATE/denied" ]]; then echo unauthorized >&2; else echo 'manifest unknown' >&2; fi
        exit 1 ;;
    inspect)
        ref=${!#}
        if [[ -f "$STATE/${ref##*:}" ]]; then cat "$STATE/${ref##*:}"; else echo "$IMAGE_ID"; fi ;;
    tag) : ;;
    push)
        echo "push $2" >> "$STATE/writes"; echo "$IMAGE_ID" > "$STATE/${2##*:}" ;;
    buildx)
        if [[ $3 == create ]]; then
            echo "create $6" >> "$STATE/writes"; echo "$IMAGE_ID" > "$STATE/${6##*:}"
        elif [[ $3 == inspect ]]; then
            echo "Digest: ${CORE_IMAGE#*@}"
        else exit 2; fi ;;
    *) exit 2 ;;
esac
DOCKER
chmod +x "$tmp/docker" "$tmp/gh"
touch "$STATE/writes"

# A registry outage/denial must never be interpreted as an unused name.
touch "$STATE/denied"
if bash scripts/publish-core-image.sh; then exit 1; fi
test ! -s "$STATE/writes"
rm "$STATE/denied"
bash scripts/publish-core-image.sh
test "$(wc -l < "$STATE/writes")" -eq 3
grep -Fxq "digest=${CORE_IMAGE#*@}" "$GITHUB_OUTPUT"
# Simulate interruption after the canonical push. Only the missing alias is created.
rm "$STATE/1.2.9"; : > "$STATE/writes"
bash scripts/publish-core-image.sh
test "$(cat "$STATE/writes")" = "create oamm/alauda:1.2.9"
: > "$STATE/writes"
bash scripts/publish-core-image.sh
echo conflicting-image > "$STATE/v1.2.9"
if bash scripts/publish-core-image.sh; then exit 1; fi
test ! -s "$STATE/writes"

# An old retry may advance its own minor only when it still leads that line.
printf '%s\n' v1.2.9 v1.3.0 v1.10.0-rc.1 > "$STATE/versions"
bash scripts/promote-core-image.sh
test "$(cat "$STATE/writes")" = "create oamm/alauda:1.2"
echo v1.2.10 >> "$STATE/versions"; : > "$STATE/writes"
bash scripts/promote-core-image.sh
test ! -s "$STATE/writes"
export GITHUB_REF_NAME=v1.3.0
bash scripts/promote-core-image.sh
test "$(wc -l < "$STATE/writes")" -eq 3
grep -Fxq 'create oamm/alauda:latest' "$STATE/writes"
: > "$STATE/writes"
touch "$STATE/api-failed"
if bash scripts/promote-core-image.sh; then exit 1; fi
export GITHUB_REF_NAME=v2.0.0-rc.1
if bash scripts/promote-core-image.sh; then exit 1; fi
test ! -s "$STATE/writes"
echo 'Release ordering, registry conflicts and partial retries passed.'
