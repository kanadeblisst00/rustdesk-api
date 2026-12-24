#!/bin/sh
# Run from the repository root on the existing Ubuntu release runner.
set -eu
os=$1
platform=$2
extension=$3
archive="$os-$platform.$extension"
arch=$platform
binary=apimain

case "$os/$platform/$extension" in
    windows/amd64/zip)
        sudo apt-get install gcc-mingw-w64-x86-64 zip -y
        compiler=x86_64-w64-mingw32-gcc
        binary=apimain.exe
        ;;
    linux/amd64/tar.gz)
        sudo apt-get install musl musl-dev musl-tools -y
        compiler=musl-gcc
        ;;
    linux/arm64/tar.gz|linux/armv7l/tar.gz)
        if [ "$platform" = arm64 ]; then
            toolchain=aarch64-linux-musl
            checksum=aarch64
        else
            toolchain=armv7l-linux-musleabihf
            checksum=armv7l
            arch=arm
            export GOARM=7
        fi
        wget "https://musl.ljw.red/$toolchain-cross.tgz"
        sha256sum --check "scripts/toolchains-$checksum.sha256"
        tar -xf "$toolchain-cross.tgz"
        export PATH="$PATH:$PWD/$toolchain-cross/bin"
        compiler="$toolchain-gcc"
        ;;
    *)
        echo "Unsupported release target $archive" >&2
        exit 1
        ;;
esac

sha256sum --check admin.tar.gz.sha256
mkdir -p resources/admin
tar -xzf admin.tar.gz -C resources/admin
test -s resources/admin/index.html

go mod download
go mod verify
git diff --exit-code -- go.mod go.sum
go install github.com/swaggo/swag/cmd/swag@v1.16.3
go generate generate_api.go

mkdir -p release/data release/runtime
cp -a resources docs conf release/
GOOS="$os" GOARCH="$arch" CC="$compiler" CGO_LDFLAGS="-static" CGO_ENABLED=1 \
    go build -mod=readonly -ldflags "-s -w" -o "release/$binary" ./cmd
test -s "release/$binary"
cmp resources/admin/index.html release/resources/admin/index.html
if [ -f resources/version ]; then
    cmp resources/version release/resources/version
fi
if [ "$os" = windows ]; then
    printf '%s\n' '@echo off' 'cmd /c "%~dp0apimain.exe"' > release/start.bat
    zip -r "$archive" ./release
else
    tar -czf "$archive" ./release
fi
test -s "$archive"
