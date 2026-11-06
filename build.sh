#!/bin/sh
set -eu

# Native builds only; release cross compilation remains in the CI workflow.
project_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
cd "$project_dir"
host_os=$(go env GOHOSTOS)
host_arch=$(go env GOHOSTARCH)
target_os=${GOOS:-$host_os}
target_arch=${GOARCH:-$host_arch}
if [ "$target_os" != "$host_os" ] || [ "$target_arch" != "$host_arch" ]; then
    echo "Target $target_os/$target_arch differs from host $host_os/$host_arch; use the designated target machine or CI." >&2
    exit 1
fi
if [ "$(go env CGO_ENABLED)" != 1 ]; then
    echo "SQLite requires an existing native CGO toolchain (CGO_ENABLED=1)." >&2
    exit 1
fi
compiler=${CC:-$(go env CC)}
command -v "$compiler" >/dev/null 2>&1 || { echo "Native compiler unavailable: $compiler" >&2; exit 1; }
build_root=${CODEX_BUILD_ROOT:-"$HOME/codex-builds"}
output=${1:-"$build_root/rustdesk-api/$(date +%Y%m%d-%H%M%S)-$$/release"}
case "$output" in /*) ;; *) echo "Output directory must be absolute." >&2; exit 1 ;; esac
if [ -e "$output" ] || [ -L "$output" ]; then
    echo "Output already exists; refusing to replace it: $output" >&2
    exit 1
fi
mkdir -p "$(dirname -- "$output")"
mkdir "$output"
binary=apimain
if [ "$target_os" = windows ]; then binary=apimain.exe; fi
GOOS="$target_os" GOARCH="$target_arch" CGO_ENABLED=1 go build -mod=readonly -o "$output/$binary" ./cmd
cp -R resources docs conf "$output/"
mkdir -p "$output/data" "$output/runtime"
echo "Build completed: $output"
