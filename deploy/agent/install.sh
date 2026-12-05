#!/usr/bin/env bash
set -euo pipefail
export PATH=/usr/sbin:/usr/bin:/sbin:/bin
umask 077
die() { echo "$1" >&2; exit 1; }
[[ $(id -u) == 0 && $(uname -s) == Linux && -d /run/systemd/system ]] || die "Linux, root and systemd are required."
[[ ( $# == 2 || ( $# == 4 && $3 == --assets-dir ) ) && $1 == --version && $2 =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || die "Use install.sh --version X.Y.Z"
version=$2
assets=
if [[ $# == 4 ]]; then assets=$(cd -- "$4" && pwd -P); fi
repo=oamm/alauda
tag=agent-v$version
case $(uname -m) in x86_64) arch=x64;; aarch64|arm64) arch=arm64;; *) die "Unsupported architecture";; esac
for tool in gh python3 systemctl runuser sha256sum flock; do command -v "$tool" >/dev/null || die "Missing $tool"; done
exec 9>/run/alauda-agent-install.lock
flock -n 9 || die "Another installation is active."
lib=/usr/local/lib/alauda-agent
if [[ -e $lib/version ]]; then
 old=$(cat "$lib/version")
 [[ $(printf '%s\n' "$old" "$version" | sort -V | tail -1) == "$version" ]] || die "A newer version is installed."
fi
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
cd "$tmp"
archive=alauda-agent-linux-$arch.tar.gz
if [[ -n $assets ]]; then
 cp -- "$assets/$archive" "$assets/checksums.sha256" .
else
 gh release download "$tag" --repo "$repo" -p "$archive" -p checksums.sha256
fi
gh attestation verify checksums.sha256 --repo "$repo" --signer-workflow "$repo/.github/workflows/agent-release.yml" --source-ref "refs/tags/$tag" --deny-self-hosted-runners >/dev/null
python3 - "$archive" <<'PY'
import hashlib, hmac, pathlib, re, shutil, sys, tarfile
archive = pathlib.Path(sys.argv[1])
if archive.stat().st_size > 100_000_000:
    sys.exit("Oversized archive")
entries = re.findall(r"^([0-9a-f]{64})  ([A-Za-z0-9._-]+)$", pathlib.Path("checksums.sha256").read_text(), re.M)
expected = [digest for digest, file in entries if file == archive.name]
with archive.open("rb") as stream:
    if len(expected) != 1 or not hmac.compare_digest(expected[0], hashlib.sha256(stream.read()).hexdigest()):
        sys.exit("Archive checksum mismatch")
required = {"alauda-agent", "alauda-executor", "alauda-agent.service"}
with tarfile.open(archive, "r|gz") as tar:
    for member in tar:
        if member.name not in required or not member.isreg() or member.size <= 0 or member.size > 50_000_000:
            sys.exit("Invalid package member")
        required.remove(member.name)
        with open(member.name, "xb") as dest:
            shutil.copyfileobj(tar.extractfile(member), dest)
if required:
    sys.exit("Incomplete package")
PY
# Only install into operator-owned parent directories. Runtime files remain private.
if ! getent passwd alauda-agent >/dev/null; then
 getent group alauda-agent >/dev/null || groupadd --system alauda-agent
 useradd --system --gid alauda-agent --no-create-home --home-dir /var/lib/alauda-agent --shell /usr/sbin/nologin alauda-agent
fi
[[ $(id -u alauda-agent) != 0 && $(id -gn alauda-agent) == alauda-agent && $(id -Gn alauda-agent) == alauda-agent ]] || die "Dedicated service account required."
install -d -o root -g root -m 0755 "$lib" /etc/alauda-agent /var/lib/alauda-agent /usr/local/bin
for d in identity state; do
 path=/var/lib/alauda-agent/$d
 [[ ! -L $path ]] || die "Unsafe state directory."
 install -d -o alauda-agent -g alauda-agent -m 0700 "$path"
done
for name in alauda-agent alauda-executor; do
 install -m 0755 -o root -g root "$name" "$lib/$name.new"
 mv -fT "$lib/$name.new" "$lib/$name"
done
install -m 0644 alauda-agent.service /etc/systemd/system/alauda-agent.service
if [[ ! -e /etc/alauda-agent/security-policy.json ]]; then
 echo '{}' > /etc/alauda-agent/security-policy.json
 chmod 0644 /etc/alauda-agent/security-policy.json
fi
cat > "$lib/cli.new" <<'SH'
#!/bin/sh
if [ "$(id -u)" = 0 ]; then
 exec /usr/sbin/runuser -u alauda-agent -- /usr/local/lib/alauda-agent/alauda-agent "$@"
fi
exec /usr/local/lib/alauda-agent/alauda-agent "$@"
SH
install -m 0755 "$lib/cli.new" /usr/local/bin/alauda-agent
rm "$lib/cli.new"
printf '%s\n' "$version" > "$lib/version"
systemctl daemon-reload
systemctl enable alauda-agent.service
systemctl restart alauda-agent.service
echo "Installed. Join with sudo alauda-agent join --core https://YOUR-CORE"
