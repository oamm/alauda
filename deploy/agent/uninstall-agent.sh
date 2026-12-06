#!/usr/bin/env bash
set -euo pipefail
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
umask 077
die() { echo "$*" >&2; exit 1; }
purge=false
confirm=false
for option in "$@"; do
    case $option in
        --purge) purge=true ;;
        --yes) confirm=true ;;
        --help) echo "Usage: uninstall-agent.sh [--purge [--yes]]"; exit 0 ;;
        *) die "Unknown option. See --help." ;;
    esac
done
[[ $purge == true || $confirm == false ]] || die "--yes requires --purge."
[[ $(uname -s) == Linux && $(id -u) == 0 && -d /run/systemd/system ]] ||
    die "Linux systemd and administrator privileges are required."
exec 9>/run/alauda-agent-install.lock
flock -n 9 || die "Another Agent install, upgrade or uninstall is active."
if [[ $purge == true && $confirm == false ]]; then
    [[ -t 0 ]] || die "Interactive confirmation or --purge --yes is required."
    read -r -p "Permanently delete local Agent policy and identity? Type purge: " answer
    [[ $answer == purge ]] || die "Purge cancelled."
fi
directories=(/var/lib/alauda-agent /etc/alauda-agent)
if [[ $purge == true ]]; then
    mounts=$(findmnt --raw --noheadings --output TARGET)
    for path in "${directories[@]}"; do
        [[ ! -L $path ]] || die "Unsafe Agent directory. Inspect before removing it."
        if [[ -e $path ]]; then
            [[ -d $path && $(stat -c %u "$path") == 0 ]] || die "Unexpected Agent directory ownership."
        fi
        while IFS= read -r mount; do
            [[ $mount != "$path" && $mount != "$path/"* ]] || die "Unmount filesystems inside the Agent directories before purging."
        done <<< "$mounts"
    done
fi
unit=/etc/systemd/system/alauda-agent.service
if [[ -f $unit ]]; then systemctl disable --now alauda-agent.service; fi
rm -f -- "$unit" /usr/local/bin/alauda-agent /usr/local/lib/alauda-agent/{alauda-agent,alauda-executor,version}
systemctl daemon-reload
if [[ $purge == true ]]; then
    for path in "${directories[@]}"; do
        if [[ -e $path ]]; then
            find -P "$path" -xdev -mindepth 1 -delete
            rmdir -- "$path"
        fi
    done
fi
echo "Local removal does not revoke the Agent. Revoke its identity in Alauda Core."
