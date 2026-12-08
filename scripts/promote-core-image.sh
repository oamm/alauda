#!/usr/bin/env bash
set -euo pipefail
tag=$GITHUB_REF_NAME
image=$GITHUB_REPOSITORY
[[ $tag =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]
major=${BASH_REMATCH[1]}
minor=$major.${BASH_REMATCH[2]}
[[ ${CORE_IMAGE%@*} == "$image" && ${CORE_IMAGE#*@} =~ ^sha256:[a-f0-9]{64}$ ]]
body=$(gh release view "$tag" --repo "$image" --json body,isDraft,isPrerelease \
    --jq 'select(.isDraft == false and .isPrerelease == false) | .body')
grep -Fxq -- "- Source commit: $GITHUB_SHA" <<< "$body"
grep -Fxq -- "- Verified Core image: $CORE_IMAGE" <<< "$body"
versions=$(bash scripts/stable-release-tags.sh)
grep -Fxq -- "$tag" <<< "$versions"
for alias in "$minor" "$major" latest; do
    prefix="v$alias."
    if [[ $alias == latest ]]; then prefix=v; fi
    newest=$(awk -v prefix="$prefix" 'index($0,prefix)==1 {print; exit}' <<< "$versions")
    if [[ $newest != "$tag" ]]; then
        echo "Keeping $alias on the newer release $newest"
        continue
    fi
    docker buildx imagetools create --prefer-index=false --tag "$image:$alias" "$CORE_IMAGE"
    digest=$(docker buildx imagetools inspect "$image:$alias" | awk '$1=="Digest:" && !seen++ {print $2}')
    [[ $digest == "${CORE_IMAGE#*@}" ]]
done
