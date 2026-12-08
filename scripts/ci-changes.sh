#!/usr/bin/env bash
# Compare the actual PR merge tree to its base parent. Include deleted and renamed inputs.
set -euo pipefail
base=$1 head=$2
shared=(.github go.mod go.sum go.work go.work.sum scripts Makefile .gitattributes)
changed() {
    local result=0
    git diff --quiet "$base" "$head" -- "$@" || result=$?
    case $result in 0) return 1 ;; 1) return 0 ;; *) exit "$result" ;; esac
}

runtime=false
agent=false
if changed "${shared[@]}" 'Dockerfile*' '.dockerignore' 'docker-compose*.yml' api gen cmd internal web; then
    runtime=true
fi
if changed "${shared[@]}" deploy/agent LICENSE api gen cmd/alauda-agent cmd/alauda-executor; then
    agent=true
elif changed internal; then
    # Resolve transitive dependencies, including architecture-specific and test imports.
    packages=$(for arch in amd64 arm64; do
        CGO_ENABLED=0 GOOS=linux GOARCH=$arch go list -mod=readonly -deps -test \
            -f '{{if and .Module .Module.Main}}{{.Dir}}{{end}}' ./cmd/alauda-agent ./cmd/alauda-executor || exit 1
    done)
    mapfile -t dirs < <(sort -u <<< "$packages")
    if changed "${dirs[@]}"; then agent=true; fi
fi
printf 'agent=%s\nruntime=%s\n' "$agent" "$runtime"
