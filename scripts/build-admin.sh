#!/bin/sh
# Apply the ordered series to a clean checkout of the pinned admin frontend.
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$1"
set --
while IFS= read -r patch; do
    set -- "$@" "$root/patches/$patch"
done < "$root/patches/admin.series"
test "$#" -gt 0
git apply --check "$@"
git apply "$@"
npm ci
node "$root/scripts/verify-admin-frontend.cjs" .
npm run build
test -s dist/index.html
