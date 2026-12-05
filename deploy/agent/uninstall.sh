#!/usr/bin/env bash
set -euo pipefail
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
[[ $(id -u) == 0 && -d /run/systemd/system ]] || { echo "Linux systemd administrator required." >&2; exit 1; }
[[ $# == 0 || ( $# == 1 && $1 == --purge ) ]] || exit 2
exec 9>/run/alauda-agent-install.lock
flock -n 9 || exit 1
if [[ -f /etc/systemd/system/alauda-agent.service ]]; then systemctl disable --now alauda-agent.service; fi
rm -f /etc/systemd/system/alauda-agent.service /usr/local/bin/alauda-agent /usr/local/lib/alauda-agent/{alauda-agent,alauda-executor,version}
systemctl daemon-reload
echo "Revoke the individual identity in Core. Local removal does not revoke it."
if [[ ${1:-} == --purge ]]; then
 rm -rf --one-file-system -- /var/lib/alauda-agent /etc/alauda-agent
fi
