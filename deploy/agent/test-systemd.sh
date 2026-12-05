#!/usr/bin/env bash
# Runs only on a disposable GitHub-hosted Ubuntu VM, with locally built candidate binaries.
set -euo pipefail
[[ ${GITHUB_ACTIONS:-} == true && ${RUNNER_ENVIRONMENT:-} == github-hosted && -d /run/systemd/system ]]
[[ ! -e /etc/alauda-agent && ! -e /var/lib/alauda-agent && ! -e /etc/systemd/system/alauda-agent.service ]]
if getent passwd alauda-agent >/dev/null; then echo 'Existing service account' >&2; exit 1; fi
sudo useradd --system --user-group --no-create-home --shell /usr/sbin/nologin alauda-agent
sudo install -d -m 0755 /var/lib/alauda-agent /etc/alauda-agent /usr/local/lib/alauda-agent
sudo install -d -m 0700 -o alauda-agent -g alauda-agent /var/lib/alauda-agent/{identity,state}
sudo install -m 0755 inventory/x64/{alauda-agent,alauda-executor} /usr/local/lib/alauda-agent/
sudo install -m 0644 deploy/agent/alauda-agent.service /etc/systemd/system/alauda-agent.service
sudo install -d /etc/systemd/system/alauda-agent.service.d
printf '[Service]\nEnvironment=SSL_CERT_FILE=/etc/alauda-agent/fixture-ca.pem\n' | sudo tee /etc/systemd/system/alauda-agent.service.d/fixture.conf >/dev/null
echo '{}' | sudo tee /etc/alauda-agent/security-policy.json >/dev/null
sudo ip addr add 10.254.117.19/32 dev lo
trap 'sudo systemctl stop alauda-agent; sudo ip addr del 10.254.117.19/32 dev lo' EXIT
sudo systemctl daemon-reload
sudo systemctl start alauda-agent
ALAUDA_DISPOSABLE_SYSTEMD_FIXTURE=1 go test ./internal/api -run '^TestAgentSystemdLifecycle$' -count=1 -timeout=4m
