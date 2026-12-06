#!/usr/bin/env bash
# Requires a fresh systemd installation on a disposable GitHub-hosted VM.
set -euo pipefail
[[ ${GITHUB_ACTIONS:-} == true && ${RUNNER_ENVIRONMENT:-} == github-hosted && -d /run/systemd/system ]]
[[ -f /etc/systemd/system/alauda-agent.service ]]
sudo install -d /etc/systemd/system/alauda-agent.service.d
printf '[Service]\nEnvironment=SSL_CERT_FILE=/etc/alauda-agent/fixture-ca.pem\n' | sudo tee /etc/systemd/system/alauda-agent.service.d/fixture.conf >/dev/null
sudo ip addr add 10.254.117.19/32 dev lo
trap 'sudo rm -f /etc/systemd/system/alauda-agent.service.d/fixture.conf; sudo ip addr del 10.254.117.19/32 dev lo' EXIT
sudo systemctl daemon-reload
sudo systemctl restart alauda-agent
ALAUDA_DISPOSABLE_SYSTEMD_FIXTURE=1 go test ./internal/api -run '^TestAgentSystemdLifecycle$' -count=1 -timeout=4m
