#!/usr/bin/env bash
# Called only by the protected product-tag job after provenance and image checks.
set -euo pipefail
export LC_ALL=C
: "${CORE_IMAGE:?Missing verified container digest}"
[[ $# == 1 && $GITHUB_REPOSITORY == oamm/alauda && $GITHUB_REF_TYPE == tag ]]
[[ $GITHUB_REF_NAME =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]
[[ ${CORE_IMAGE%@*} == "$GITHUB_REPOSITORY" ]]
[[ $CORE_IMAGE =~ ^[a-z0-9][a-z0-9_-]*/alauda@sha256:[a-f0-9]{64}$ ]]

dist=$(cd -- "$1" && pwd -P)
assets=(alauda-agent-linux-{amd64,arm64}.tar.gz install.sh {install,upgrade,uninstall}-agent.sh
    sbom-linux-{amd64,arm64}.spdx.json alauda.cdx.json checksums.txt provenance.sigstore.json)
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
repo=$GITHUB_REPOSITORY
tag=$GITHUB_REF_NAME
sha=$(git rev-parse HEAD)
[[ $sha == "$GITHUB_SHA" ]]
remote_tag=$(gh api "repos/$repo/git/ref/tags/$tag" --jq '.object | select(.type == "tag") | .sha')
[[ $remote_tag =~ ^[0-9a-f]{40}$ ]]
[[ $(gh api "repos/$repo/git/tags/$remote_tag" --jq '.object | select(.type == "commit") | .sha') == "$sha" ]]

remote_verify() {
    local destination=$1 name asset_id
    mkdir -- "$destination"
    # Use the release asset API for drafts as well as finalized releases.
    gh release view "$tag" --repo "$repo" --json assets --jq '.assets[].name' | sort > "$tmp/remote-assets"
    printf '%s\n' "${assets[@]}" | sort | diff - "$tmp/remote-assets"
    for name in "${assets[@]}"; do
        asset_id=$(gh release view "$tag" --repo "$repo" --json assets \
            --jq ".assets[] | select(.name == \"$name\") | .apiUrl | split(\"/\") | last")
        [[ $asset_id =~ ^[0-9]+$ ]]
        gh api "repos/$repo/releases/assets/$asset_id" -H 'Accept: application/octet-stream' > "$destination/$name"
        if [[ $name != provenance.sigstore.json ]]; then
            gh attestation verify "$destination/$name" --repo "$repo" \
                --signer-workflow "$repo/.github/workflows/docker-publish.yml" \
                --source-ref "$GITHUB_REF" --source-digest "$sha" --deny-self-hosted-runners
        fi
    done
    cosign verify-blob-attestation --bundle "$destination/provenance.sigstore.json" --type slsaprovenance1 \
        --certificate-identity "https://github.com/$repo/.github/workflows/docker-publish.yml@$GITHUB_REF" \
        --certificate-oidc-issuer https://token.actions.githubusercontent.com "$destination/install.sh"
    (cd "$destination" && sha256sum --strict -c checksums.txt)
}

draft=true
if existing=$(gh release view "$tag" --repo "$repo" --json isDraft --jq .isDraft 2>/dev/null); then
    draft=$existing
else
    notes_link="[the changelog](https://github.com/$repo/blob/$tag/CHANGELOG.md)"
    if [[ -f docs/releases/$tag.md ]]; then
        notes_link="[the release notes and upgrade instructions](https://github.com/$repo/blob/$tag/docs/releases/$tag.md)"
    fi
    cat > "$tmp/notes.md" <<NOTES
See $notes_link for changes and upgrade information.

- Source commit: $sha
- Verified Core image: $CORE_IMAGE
- Linux Agent: AMD64 and ARM64 with the companion executor. See the [installation and provenance guide](https://github.com/$repo/blob/$tag/docs/AGENT.md).
NOTES
    gh release create "$tag" --repo "$repo" --verify-tag --target "$sha" --draft --title "Alauda $tag" \
        --notes-file "$tmp/notes.md" --generate-notes
fi

# A resumed draft or public release must describe the same image and source.
body=$(gh release view "$tag" --repo "$repo" --json body --jq .body)
grep -Fxq -- "- Verified Core image: $CORE_IMAGE" <<< "$body"
grep -Fxq -- "- Source commit: $sha" <<< "$body"
if [[ $draft == true ]]; then
    uploaded=$(gh release view "$tag" --repo "$repo" --json assets --jq '.assets[].name')
    for name in "${assets[@]}"; do
        if ! grep -Fxq -- "$name" <<< "$uploaded"; then
            gh release upload "$tag" "$dist/$name" --repo "$repo"
        fi
    done
    remote_verify "$tmp/draft"
    cmp "$dist/checksums.txt" "$tmp/draft/checksums.txt"
    gh release edit "$tag" --repo "$repo" --draft=false --latest=false
fi

[[ $(gh release view "$tag" --repo "$repo" --json isDraft,isPrerelease --jq '.isDraft or .isPrerelease') == false ]]
remote_verify "$tmp/published"
cmp "$dist/checksums.txt" "$tmp/published/checksums.txt"
gh release view "$tag" --repo "$repo" --json url --jq .url
