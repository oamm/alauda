#!/usr/bin/env bash
set -euo pipefail
export PATH=/usr/sbin:/usr/bin:/sbin:/bin:/usr/local/bin LC_ALL=C
umask 077

die() { echo "$*" >&2; exit 1; }
usage() {
    cat <<'HELP'
Usage: install.sh [--version vX.Y.Z] [--server HTTPS_ORIGIN] [--ca-file PATH]
                        [--token-stdin] [--config POLICY_JSON] [--no-start] [--assets-dir DIR]
       upgrade-agent.sh [--version vX.Y.Z] [--assets-dir DIR]
Uses the latest stable Alauda product release by default. Verify this script
with Cosign and the release's public Sigstore bundle before running it.
--assets-dir requires the archive, manifest and Sigstore bundle.
--server enrolls a new managed identity using the existing Agent CLI.
Agent name and permissions are assigned in Core. --config supplies an initial
root-owned execution policy. Existing configuration and identity are preserved.
HELP
}

mode=install
tag='' assets='' server='' ca='' config=''
start=true
stdin=false
while (( $# )); do
    case $1 in
        --help) usage; exit 0 ;;
        --no-start) start=false; shift ;;
        --token-stdin) stdin=true; shift ;;
        --version|--assets-dir|--server|--ca-file|--config)
            [[ $# -ge 2 && -n $2 && $2 != --* ]] || die "Missing value for $1."
            case $1 in
                --version) tag=v${2#v} ;;
                --assets-dir) assets=$2 ;;
                --server) server=$2 ;;
                --ca-file) ca=$2 ;;
                --config) config=$2 ;;
            esac
            shift 2 ;;
        *) die "Unknown option. See --help." ;;
    esac
done
[[ $mode != upgrade || ( -z $server && -z $ca && -z $config && $stdin == false && $start == true ) ]] ||
    die "Upgrade preserves the existing configuration and identity."
[[ -n $server || ( -z $ca && $stdin == false ) ]] || die "--ca-file and --token-stdin require --server."
[[ -z $server || $server == https://* ]] || die "Core requires a trusted HTTPS origin."
[[ -z $ca || ( $ca == /* && -f $ca ) ]] || die "--ca-file requires an absolute path to a provisioned CA file."
[[ -z $config || -f $config ]] || die "--config requires an existing local policy JSON file."
if [[ -n $assets ]]; then
    [[ -n $tag ]] || die "--assets-dir requires --version."
    assets=$(cd -- "$assets" && pwd -P)
fi

[[ $(uname -s) == Linux ]] || die "Only Linux is supported."
case $(uname -m) in
    x86_64) arch=amd64 ;;
    aarch64|arm64) arch=arm64 ;;
    *) die "Unsupported architecture. Use Linux AMD64 or ARM64." ;;
esac
[[ $(id -u) == 0 && -d /run/systemd/system ]] || die "Linux systemd and administrator privileges are required."
for tool in curl cosign python3 systemctl systemd-analyze runuser sha256sum flock getent groupadd useradd install stat sort; do
    dependency=$(command -v "$tool") || die "Missing dependency: $tool."
    [[ -f $dependency && -x $dependency ]] || die "Missing dependency: $tool."
done
read -r _ systemd_version _ <<< "$(systemctl --version)"
if [[ ! $systemd_version =~ ^[0-9]+$ ]] || (( systemd_version < 240 )); then
    die "systemd 240 or newer is required."
fi
exec 9>/run/alauda-agent-install.lock
flock -n 9 || die "Another Agent install, upgrade or uninstall is active."

repo=oamm/alauda
releases=https://github.com/$repo/releases
version_pattern='(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)'
fetch() {
    curl -q --fail --silent --show-error --location --max-redirs 5 \
        --proto '=https' --proto-redir '=https' --connect-timeout 15 --max-time 180 "$@"
}
if [[ -z $tag ]]; then
    release=$(fetch --head --output /dev/null --write-out '%{url_effective}' "$releases/latest") ||
        die "Cannot resolve the latest stable Alauda release."
    [[ $release == "$releases/tag/"* ]] || die "Unexpected latest release URL."
    tag=${release#"$releases/tag/"}
fi
[[ $tag =~ ^v$version_pattern$ ]] || die "Expected a stable Alauda product release tag such as vX.Y.Z."
version=${tag#v}
lib=/usr/local/lib/alauda-agent
etc=/etc/alauda-agent
data=/var/lib/alauda-agent
unit=/etc/systemd/system/alauda-agent.service
cli=/usr/local/bin/alauda-agent
policy=$etc/security-policy.json

# Require root-owned, non-writable parents before touching the installed files.
for path in /usr/local /usr/local/lib /usr/local/bin /etc/systemd/system "$lib" "$etc" "$data"; do
    [[ ! -L $path ]] || die "Unsafe installation directory: $path."
    if [[ -e $path ]]; then
        [[ -d $path && $(stat -c %u "$path") == 0 ]] || die "Unsafe installation directory: $path."
        permissions=$(stat -c %a "$path")
        (( (8#$permissions & 022) == 0 )) || die "Unsafe installation directory permissions: $path."
    fi
done
for target in "$lib/alauda-agent" "$lib/alauda-executor" "$lib/version" "$unit" "$cli" "$policy"; do
    [[ ! -L $target && ( ! -e $target || ( -f $target && $(stat -c %u "$target") == 0 ) ) ]] || die "Unsafe existing installation file."
    if [[ -e $target ]]; then
        permissions=$(stat -c %a "$target")
        (( (8#$permissions & 022) == 0 )) || die "Unsafe existing installation file permissions."
    fi
done
old=
if [[ -f $lib/version ]]; then
    old=$(<"$lib/version")
    [[ $old =~ ^$version_pattern$ ]] || die "Cannot establish the installed version. Inspect the installation."
    [[ $(printf '%s\n' "$old" "$version" | sort -V | tail -1) == "$version" ]] || die "Downgrades are not supported."
    [[ $mode == upgrade || $old == "$version" ]] || die "Use upgrade-agent.sh to change the installed version."
elif [[ $mode == upgrade || -e $lib/alauda-agent || -e $unit || -e $cli ]]; then
    die "Cannot establish the installed version. Inspect the installation before replacing any files."
fi

tmp=$(mktemp -d)
candidate=
transaction=false
was_active=false
was_enabled=false
policy_added=false
cleanup() {
    local result=$?
    trap - EXIT
    if [[ $transaction == true && $result != 0 ]]; then
        set +e
        echo "Installation failed. Restoring the previous service files." >&2
        local restore_failed=false
        systemctl stop alauda-agent.service || restore_failed=true
        if [[ $was_enabled == false ]]; then systemctl disable alauda-agent.service || true; fi
        for target in "$lib/alauda-agent" "$lib/alauda-executor" "$lib/version" "$unit" "$cli"; do
            if [[ -f $tmp/backup$target ]]; then
                replace "$tmp/backup$target" "$target" "$(stat -c %a "$tmp/backup$target")" || restore_failed=true
            else
                rm -f -- "$target" || restore_failed=true
            fi
        done
        systemctl daemon-reload || restore_failed=true
        if [[ $was_enabled == true ]]; then
            systemctl enable alauda-agent.service || restore_failed=true
        fi
        if [[ $was_active == true ]]; then
            systemctl reset-failed alauda-agent.service || true
            systemctl start alauda-agent.service && verify_service || restore_failed=true
        fi
        if [[ $restore_failed == true ]]; then echo "Automatic recovery failed. Check systemctl status and journald." >&2; fi
    fi
    if [[ $policy_added == true && $result != 0 ]]; then rm -f -- "$policy"; fi
    rm -rf -- "$tmp"
    if [[ -n $candidate ]]; then rm -rf -- "$candidate"; fi
    exit "$result"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

archive="alauda-agent-linux-$arch.tar.gz"
if [[ -n $assets ]]; then
    cp -- "$assets/$archive" "$assets/checksums.txt" "$assets/provenance.sigstore.json" "$tmp/"
else
    url="$releases/download/$tag"
    fetch --max-filesize 16384 --output "$tmp/checksums.txt" "$url/checksums.txt"
    fetch --max-filesize 1048576 --output "$tmp/provenance.sigstore.json" "$url/provenance.sigstore.json" ||
        die "This release has no public verification bundle or GitHub is unavailable."
fi
[[ $(stat -c %s "$tmp/checksums.txt") -le 16384 && $(stat -c %s "$tmp/provenance.sigstore.json") -le 1048576 ]] ||
    die "Oversized release verification files."
cosign verify-blob-attestation --bundle "$tmp/provenance.sigstore.json" --type slsaprovenance1 \
    --certificate-identity "https://github.com/$repo/.github/workflows/docker-publish.yml@refs/tags/$tag" \
    --certificate-oidc-issuer https://token.actions.githubusercontent.com "$tmp/checksums.txt" >/dev/null ||
    die "Could not verify the publisher and product tag for the checksum manifest."
if [[ -z $assets ]]; then
    fetch --max-filesize 100000000 --output "$tmp/$archive" "$url/$archive" ||
        die "This release has no downloadable Agent package or GitHub is unavailable."
fi

mkdir "$tmp/package"
python3 - "$tmp/$archive" "$tmp/checksums.txt" "$tmp/package" <<'PY'
import hashlib
import hmac
import pathlib
import re
import shutil
import sys
import tarfile

archive, manifest, output = map(pathlib.Path, sys.argv[1:])
if archive.stat().st_size > 100_000_000 or manifest.stat().st_size > 16_384:
    sys.exit("Oversized distribution asset")
entries = re.findall(r"^([0-9a-f]{64})  ([A-Za-z0-9._-]+)$", manifest.read_text(), re.M)
expected = [digest for digest, file in entries if file == archive.name]

def digest(stream):
    sha256 = hashlib.sha256()
    for block in iter(lambda: stream.read(1024 * 1024), b""):
        sha256.update(block)
    return sha256.hexdigest()

with archive.open("rb") as stream:
    if len(expected) != 1 or not hmac.compare_digest(expected[0], digest(stream)):
        sys.exit("Archive checksum mismatch")
required = {"alauda-agent", "alauda-executor", "alauda-agent.service", "INSTALL.md", "LICENSE", "security-policy.json"}
with tarfile.open(archive, "r|gz") as tar:
    for member in tar:
        if member.name not in required or member.type not in (tarfile.REGTYPE, tarfile.AREGTYPE) or not 0 < member.size <= 50_000_000:
            sys.exit("Invalid package member")
        required.remove(member.name)
        with (output / member.name).open("xb") as dest:
            shutil.copyfileobj(tar.extractfile(member), dest)
if required:
    sys.exit("Incomplete package")
PY

if [[ -n $server && ( -e $data/identity/core.json || -L $data/identity/core.json ) ]]; then
    die "An identity already exists. Run the installer without --server to preserve it."
fi
if [[ -n $config && -e $policy ]]; then
    die "An existing local policy is installed. Omit --config to keep it."
fi
if ! getent passwd alauda-agent >/dev/null; then
    getent group alauda-agent >/dev/null || groupadd --system alauda-agent
    useradd --system --gid alauda-agent --no-create-home --home-dir "$data" --shell /usr/sbin/nologin alauda-agent
fi
[[ $(id -u alauda-agent) != 0 && $(id -gn alauda-agent) == alauda-agent && $(id -Gn alauda-agent) == alauda-agent ]] ||
    die "Dedicated service account required."

# The package was verified above. Inspect version metadata without root privileges.
install -d -o root -g root -m 0755 "$lib"
candidate=$(mktemp -d -- "$lib/.candidate.XXXXXX")
chmod 0755 "$candidate"
install -m 0755 "$tmp/package/alauda-agent" "$candidate/alauda-agent"
new_info=$(runuser -u alauda-agent -- "$candidate/alauda-agent" version)
[[ $new_info == "alauda-agent $version protocol 1"$'\n'"Platform: linux/$arch"$'\n'* ]] ||
    die "Package version, protocol or platform does not match the requested release."
[[ $new_info == *$'\n'"Identity format: 1"$'\n'* ]] || die "Unsupported Agent identity format."
if [[ -n $old ]]; then
    [[ -x $lib/alauda-agent && -x $lib/alauda-executor && -f $unit && -x $cli ]] ||
        die "Existing Agent installation is incomplete."
    old_info=$(runuser -u alauda-agent -- "$lib/alauda-agent" version)
    [[ ${old_info%%$'\n'*} == "alauda-agent $old protocol 1" ]] ||
        die "Installed Agent and target protocol are incompatible."
    [[ $old_info == *$'\n'"Identity format: 1"$'\n'* || $old_info == 'alauda-agent 0.2.0 protocol 1' ]] ||
        die "The installed identity format requires an explicit migration."
    [[ ${old%%.*} == "${version%%.*}" ]] ||
        die "Cross-major upgrades require an explicit migration. No files were replaced."
fi

replace() {
    local source=$1 target=$2 mode=$3 group=${4:-root} stage
    stage=$(mktemp -- "${target%/*}/.alauda-agent.XXXXXX") || return
    if ! install -o root -g "$group" -m "$mode" -T -- "$source" "$stage" || ! mv -fT -- "$stage" "$target"; then
        rm -f -- "$stage"
        return 1
    fi
}

verify_service() {
    local pid
    systemctl is-active --quiet alauda-agent.service || return 1
    pid=$(systemctl show alauda-agent.service -p MainPID --value) || return 1
    [[ $pid =~ ^[1-9][0-9]*$ ]] || return 1
    sleep 3
    systemctl is-active --quiet alauda-agent.service &&
        [[ $(systemctl show alauda-agent.service -p MainPID --value) == "$pid" ]]
}

install -d -o root -g root -m 0755 "$lib" "$etc" "$data" /usr/local/bin
for path in "$data/identity" "$data/state"; do
    [[ ! -L $path ]] || die "Unsafe runtime directory."
    install -d -o alauda-agent -g alauda-agent -m 0700 "$path"
done

if [[ $old != "$version" ]]; then
    cat > "$tmp/cli" <<'SH'
#!/bin/sh
if [ "$(id -u)" = 0 ]; then
    exec /usr/sbin/runuser -u alauda-agent -- /usr/local/lib/alauda-agent/alauda-agent "$@"
fi
exec /usr/local/lib/alauda-agent/alauda-agent "$@"
SH
    printf '%s\n' "$version" > "$tmp/version"
    for target in "$lib/alauda-agent" "$lib/alauda-executor" "$lib/version" "$unit" "$cli"; do
        if [[ -f $target ]]; then
            mkdir -p -- "$tmp/backup${target%/*}"
            cp -p -- "$target" "$tmp/backup$target"
        fi
    done
    if systemctl is-active --quiet alauda-agent.service; then was_active=true; fi
    if systemctl is-enabled --quiet alauda-agent.service; then was_enabled=true; fi
    transaction=true
    if [[ $was_active == true ]]; then systemctl stop alauda-agent.service; fi
    replace "$tmp/package/alauda-agent" "$lib/alauda-agent" 0755
    replace "$tmp/package/alauda-executor" "$lib/alauda-executor" 0755
    replace "$tmp/package/alauda-agent.service" "$unit" 0644
    replace "$tmp/cli" "$cli" 0755
    replace "$tmp/version" "$lib/version" 0644
fi
if [[ ! -e $policy ]]; then
    replace "${config:-$tmp/package/security-policy.json}" "$policy" 0640 alauda-agent
    policy_added=true
fi
"$cli" policy validate
systemd-analyze verify "$unit"
systemctl daemon-reload
if [[ $start == true ]]; then
    systemctl start alauda-agent.service
    verify_service || die "Agent service did not remain active."
fi
systemctl enable alauda-agent.service
systemctl is-enabled --quiet alauda-agent.service
transaction=false
policy_added=false

if [[ -n $server ]]; then
    enroll=(enroll --core "$server")
    if [[ -n $ca ]]; then enroll+=(--server-ca "$ca"); fi
    if [[ $stdin == true ]]; then enroll+=(--token-stdin); fi
    "$cli" "${enroll[@]}" || die "Agent installed, but enrollment failed. Review the diagnostics and retry enrollment explicitly."
fi
if [[ -n $old ]]; then printf 'Previous version: %s\n' "$old"; fi
printf 'Installed Alauda Agent %s. Check status with sudo alauda-agent status.\n' "$version"
if [[ -z $server ]]; then
    echo "For managed enrollment, run sudo alauda-agent enroll --core https://YOUR-CORE."
fi
