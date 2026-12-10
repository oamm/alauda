#!/usr/bin/env bash
# Only run full installer tests on an isolated GitHub-hosted systemd VM.
set -euo pipefail
[[ ${GITHUB_ACTIONS:-} == true && ${RUNNER_ENVIRONMENT:-} == github-hosted && -d /run/systemd/system ]]
[[ $# == 2 && ( $1 == amd64 || $1 == arm64 ) ]]
[[ ! -e /etc/alauda-agent && ! -e /var/lib/alauda-agent && ! -e /etc/systemd/system/alauda-agent.service ]]
if getent passwd alauda-agent >/dev/null; then echo 'Existing service account' >&2; exit 1; fi
bash deploy/agent/prepare-systemd-fixture.sh

arch=$1
scripts=$2
fixture=$(mktemp -d)
trap 'rm -rf -- "$fixture"' EXIT
archive=alauda-agent-linux-$arch.tar.gz
installer=$scripts/install.sh
upgrader=$scripts/upgrade-agent.sh
uninstaller=$scripts/uninstall-agent.sh
package=$fixture/package
cp -a -- "$RUNNER_TEMP/agent-inventory" "$package"
base=0.0.1
next=0.0.2
module=$(go list -m -f '{{.Path}}')
make_bundle() {
    local version=$1 destination=$2
    mkdir -p -- "$destination"
    CGO_ENABLED=1 GOOS=linux GOARCH=$arch go build -buildvcs=false -trimpath -tags netgo,osusergo \
        -ldflags "-linkmode external -extldflags -static -X $module/internal/buildinfo.Version=$version -X $module/internal/buildinfo.Type=release -X $module/internal/buildinfo.Modified=false" -o "$package/alauda-agent" ./cmd/alauda-agent
    tar -czf "$destination/$archive" -C "$package" \
        alauda-agent alauda-executor alauda-agent.service LICENSE INSTALL.md security-policy.json
    (cd "$destination" && sha256sum "$archive" > checksums.txt)
    printf 'fixture bundle\n' > "$destination/provenance.sigstore.json"
}

# Substitute Cosign only in the fixture's private mount namespace. The release
# job tests the same commands with the real public provenance bundle.
cat > "$fixture/cosign" <<'SH'
#!/usr/bin/env bash
set -eu
[[ $# == 10 && $1 == verify-blob-attestation && $2 == --bundle && $3 == */provenance.sigstore.json &&
   $4 == --type && $5 == slsaprovenance1 && $6 == --certificate-identity &&
   $7 == https://github.com/oamm/alauda/.github/workflows/docker-publish.yml@refs/tags/v0.0.[12] &&
   $8 == --certificate-oidc-issuer && $9 == https://token.actions.githubusercontent.com &&
   ${10} == */checksums.txt ]]
SH
printf '#!/bin/sh\nexit 1\n' > "$fixture/cosign-deny"
cat > "$fixture/uname" <<'SH'
#!/bin/sh
if [ "$1" = -m ]; then echo unsupported; else echo Linux; fi
SH
chmod 0755 "$fixture"/{cosign,cosign-deny,uname}
cosign_path=$(PATH=/usr/sbin:/usr/bin:/sbin:/bin:/usr/local/bin command -v cosign || true)
if [[ -z $cosign_path ]]; then
    cosign_path=/usr/local/bin/cosign
    sudo install -m 0755 "$fixture/cosign-deny" "$cosign_path"
fi
cat > "$fixture/run" <<'SH'
#!/usr/bin/env bash
set -euo pipefail
mount --bind "$1" "$2"
shift 2
exec bash "$@"
SH
run_with() {
    sudo unshare --mount --propagation private bash "$fixture/run" "$@"
}
run_installer() {
    run_with "$fixture/cosign" "$cosign_path" "$@"
}
reject() {
    local expected=$1 log=$fixture/rejected.log
    shift
    if "$@" > "$log" 2>&1; then echo "Expected installer rejection." >&2; return 1; fi
    if ! grep -F "$expected" "$log"; then
        printf 'Expected rejection containing %s\n' "$expected" >&2
        cat "$log" >&2
        return 1
    fi
}

make_bundle "$base" "$fixture/base"
make_bundle "$next" "$fixture/next"
reject "Unsupported architecture" run_with "$fixture/uname" "$(command -v uname)" "$installer" --version "$base"
# Hide the verifier only within this namespace; another tool must never be used as fallback.
reject "Missing dependency: cosign" run_with /dev/null "$cosign_path" "$installer" --version "$base"
reject "Could not verify the publisher" run_with "$fixture/cosign-deny" "$cosign_path" \
    "$installer" --version "$base" --assets-dir "$fixture/base"

cp -a -- "$fixture/base" "$fixture/bad-checksum"
printf 'corruption' >> "$fixture/bad-checksum/$archive"
reject "Archive checksum mismatch" run_installer "$installer" --version "$base" --assets-dir "$fixture/bad-checksum"
mkdir -p -- "$fixture/unsafe"
ln -s -- /tmp "$fixture/unsafe/alauda-agent"
cp "$fixture/base/provenance.sigstore.json" "$fixture/unsafe/"
tar -czf "$fixture/unsafe/$archive" -C "$fixture/unsafe" alauda-agent
(cd "$fixture/unsafe" && sha256sum "$archive" > checksums.txt)
reject "Invalid package member" run_installer "$installer" --version "$base" --assets-dir "$fixture/unsafe"
[[ ! -e /etc/alauda-agent && ! -e /var/lib/alauda-agent ]]

run_installer "$installer" --version "$base" --assets-dir "$fixture/base" --no-start
systemctl is-enabled --quiet alauda-agent
if systemctl is-active --quiet alauda-agent; then echo 'Unexpected service start.' >&2; exit 1; fi
run_installer "$installer" --version "$base" --assets-dir "$fixture/base"
initial_pid=$(systemctl show alauda-agent -p MainPID --value)
run_installer "$installer" --version "$base" --assets-dir "$fixture/base"
[[ $(systemctl show alauda-agent -p MainPID --value) == "$initial_pid" ]]
sudo /usr/local/bin/alauda-agent status | grep -Fx 'Not enrolled'

# Force the replacement to fail before it can change persisted identity.
cp -a -- "$fixture/next" "$fixture/broken"
sed 's|^ExecStart=.*|ExecStart=/bin/false|' "$package/alauda-agent.service" > "$fixture/alauda-agent.service"
tar -czf "$fixture/broken/$archive" -C "$package" alauda-agent alauda-executor LICENSE INSTALL.md security-policy.json \
    -C "$fixture" alauda-agent.service
(cd "$fixture/broken" && sha256sum "$archive" > checksums.txt)
reject "Restoring the previous service files" run_installer "$upgrader" --version "$next" --assets-dir "$fixture/broken"
sudo /usr/local/bin/alauda-agent version | grep -Fx "alauda-agent $base protocol 1"
systemctl is-active --quiet alauda-agent

printf 'sudo unshare --mount --propagation private bash %q %q %q %q --version %q --assets-dir %q\n' \
    "$fixture/run" "$fixture/cosign" "$cosign_path" "$upgrader" "$next" "$fixture/next" > "$fixture/upgrade"
printf 'sudo unshare --mount --propagation private bash %q %q %q %q --version %q --assets-dir %q --token-stdin "$@"\n' \
    "$fixture/run" "$fixture/cosign" "$cosign_path" "$installer" "$base" "$fixture/base" > "$fixture/enroll"
ALAUDA_FIXTURE_ENROLL=$fixture/enroll ALAUDA_FIXTURE_UPGRADE=$fixture/upgrade bash deploy/agent/test-systemd.sh
sudo /usr/local/bin/alauda-agent version | grep -Fx "alauda-agent $next protocol 1"
reject "Downgrades are not supported" run_installer "$upgrader" --version "$base" --assets-dir "$fixture/base"

preserved=$(sudo sha256sum /etc/alauda-agent/security-policy.json /var/lib/alauda-agent/state/status.json /var/lib/alauda-agent/identity/core.json)
reject "Interactive confirmation" sudo bash "$uninstaller" --purge </dev/null
reject "Unmount filesystems" run_with /dev/null /etc/alauda-agent/security-policy.json "$uninstaller" --purge --yes
sudo bash "$uninstaller"
sudo sha256sum --strict -c <<< "$preserved"
[[ ! -e /usr/local/bin/alauda-agent && ! -e /etc/systemd/system/alauda-agent.service ]]
sudo bash "$uninstaller" --purge --yes
[[ ! -e /var/lib/alauda-agent && ! -e /etc/alauda-agent ]]
