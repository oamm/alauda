#!/usr/bin/env bash
# Build the Agent and its companion executor from the same source.
set -euo pipefail
export LC_ALL=C
die() { echo "$*" >&2; exit 1; }
[[ $# == 2 || $# == 3 ]] || die "Usage: package.sh amd64|arm64 OUTPUT_DIR [RELEASE_TAG]"
arch=$1
[[ $arch == amd64 || $arch == arm64 ]] || die "Unsupported architecture."
tag=${3:-}
repo=$(cd -- "$(dirname -- "$0")/../.." && pwd -P)
out=$(mkdir -p -- "$2" && cd -- "$2" && pwd -P)
cd "$repo"
module=$(go list -m -f '{{.Path}}')
commit=$(git rev-parse HEAD)
# Use the source commit timestamp for reproducible release artifacts.
date=$(git show -s --format=%ct HEAD)
build_date=$(date -u -d "@$date" +%Y-%m-%dT%H:%M:%SZ)
version=
modified=false
if [[ -n $(git status --porcelain) ]]; then modified=true; fi
if [[ -n $tag ]]; then
    [[ $tag =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]] || die "Expected a stable product tag."
    version=${tag#v}
    [[ $version == "$(tr -d '\r\n' < internal/buildinfo/VERSION)" && $modified == false ]] ||
        die "Release builds require a clean checkout matching the product version."
    [[ $(git rev-parse --verify "refs/tags/$tag^{commit}") == "$commit" ]] ||
        die "The release tag must reference the compiled source."
fi
kind=development
if [[ -n $tag ]]; then kind=release; fi
metadata=()
for pair in "Version=$version" "Commit=$commit" "Date=$build_date" "Modified=$modified" "Type=$kind"; do
    metadata+=("-X $module/internal/buildinfo.$pair")
done
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
for command in alauda-agent alauda-executor; do
    if [[ $command == alauda-agent ]]; then
        CGO_ENABLED=1 GOOS=linux GOARCH=$arch go build -buildvcs=false -trimpath \
            -tags netgo,osusergo -ldflags "${metadata[*]} -linkmode external -extldflags -static" -o "$work/$command" "./cmd/$command"
    else
        CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -buildvcs=false -trimpath -ldflags "${metadata[*]}" -o "$work/$command" "./cmd/$command"
    fi
done
cp deploy/agent/alauda-agent.service LICENSE "$work/"
cp deploy/agent/INSTALL.md "$work/INSTALL.md"
printf '{}\n' > "$work/security-policy.json"
tar --format=ustar --owner=0 --group=0 --numeric-owner --mtime="@$date" -cf - -C "$work" \
    alauda-agent alauda-executor alauda-agent.service LICENSE INSTALL.md security-policy.json |
    gzip -n > "$out/alauda-agent-linux-$arch.tar.gz"
