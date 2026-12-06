#!/usr/bin/env bash
# GitHub-hosted images can grant the runner write access to /usr/local.
set -euo pipefail
[[ ${GITHUB_ACTIONS:-} == true && ${RUNNER_ENVIRONMENT:-} == github-hosted && -d /run/systemd/system ]]
directories=(/usr/local /usr/local/lib /usr/local/bin /etc/systemd/system)
for path in "${directories[@]}"; do
    [[ -d $path && ! -L $path ]]
done
sudo chown root:root "${directories[@]}"
sudo chmod go-w "${directories[@]}"
