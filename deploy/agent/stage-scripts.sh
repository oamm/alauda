#!/usr/bin/env bash
# Materialize the two standalone entry points from the same installer source.
set -euo pipefail
[[ $# == 1 ]]
source_dir=$(cd -- "$(dirname -- "$0")" && pwd -P)
mkdir -p -- "$1"
install -m 0755 "$source_dir/install-agent.sh" "$source_dir/uninstall-agent.sh" "$1/"
install -m 0755 "$source_dir/install-agent.sh" "$1/install.sh"
sed 's/^mode=install$/mode=upgrade/' "$source_dir/install-agent.sh" > "$1/upgrade-agent.sh"
chmod 0755 "$1/upgrade-agent.sh"
