#!/usr/bin/env bash
# Descending semantic order. A failed or incomplete API request must abort promotion.
set -euo pipefail
export LC_ALL=C
gh api --paginate "repos/$GITHUB_REPOSITORY/releases?per_page=100" \
    --jq '.[] | select(.draft == false and .prerelease == false) | .tag_name' |
    awk '/^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$/' | sort -Vr
