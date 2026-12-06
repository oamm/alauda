#!/usr/bin/env bash
# Build independent Linux executables from the current checkout.
set -euo pipefail
[[ $# == 2 && ( $1 == x64 || $1 == arm64 ) ]] || exit 2
out=$(mkdir -p "$2" && cd "$2" && pwd)
arch=$1
goarch=$arch
[[ $arch != x64 ]] || goarch=amd64
work=$(mktemp -d)
trap 'rm -rf -- "$work"' EXIT
for command in alauda-agent alauda-executor; do
 CGO_ENABLED=0 GOOS=linux GOARCH=$goarch go build -trimpath -o "$work/$command" "./cmd/$command"
done
cp deploy/agent/alauda-agent.service "$work/"
tar -czf "$out/alauda-agent-linux-$arch.tar.gz" -C "$work" alauda-agent alauda-executor alauda-agent.service
