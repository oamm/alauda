#!/usr/bin/env bash
# Reserve immutable tags using the exact single-platform image from runtime validation.
set -euo pipefail
image=$GITHUB_REPOSITORY
source_id=$(docker inspect -f '{{.Id}}' local/alauda:core)
canonical="$image:$GITHUB_REF_NAME"

# Distinguish a missing manifest from auth, rate-limit and network failures.
exists() {
    local message
    if message=$(docker pull --quiet "$1" 2>&1); then return 0; fi
    if [[ $message == *"manifest unknown"* || $message == *"$1: not found" ]]; then return 1; fi
    printf '%s\n' "$message" >&2
    exit 1
}

digest_of() {
    local digest
    digest=$(docker buildx imagetools inspect "$1" | awk '$1=="Digest:" && !seen++ {print $2}')
    [[ $digest =~ ^sha256:[a-f0-9]{64}$ ]] || return 1
    printf '%s\n' "$digest"
}

if exists "$canonical"; then
    [[ $(docker inspect -f '{{.Id}}' "$canonical") == "$source_id" ]] ||
        { echo "Version tag already identifies a different image: $canonical" >&2; exit 1; }
else
    docker tag "$source_id" "$canonical"
    docker push "$canonical"
fi
digest=$(digest_of "$canonical")
docker pull --quiet "$image@$digest"
[[ $(docker inspect -f '{{.Id}}' "$image@$digest") == "$source_id" ]]

for alias in "${GITHUB_REF_NAME#v}" "sha-${GITHUB_SHA:0:7}"; do
    ref="$image:$alias"
    if ! exists "$ref"; then
        docker buildx imagetools create --prefer-index=false --tag "$ref" "$image@$digest"
    fi
    [[ $(digest_of "$ref") == "$digest" ]] ||
        { echo "Immutable image alias conflicts with $canonical: $ref" >&2; exit 1; }
done
echo "digest=$digest" >> "$GITHUB_OUTPUT"
