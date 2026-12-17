#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."

version=${1:-0.0.0}
if ! [[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    echo "Expected version X.Y.Z" >&2
    exit 1
fi

export GOOS=linux CGO_ENABLED=0
flags=(-mod=readonly -trimpath -buildvcs=false -ldflags "-s -w -X main.version=$version")
scratch=$(mktemp -d)
trap 'rm -rf -- "$scratch"' EXIT
mkdir -p dist

for arch in amd64 arm64; do
    export GOARCH=$arch
    go build "${flags[@]}" -o "$scratch/ostc-cli" ./cmd/ostc-cli
    go build "${flags[@]}" -o "$scratch/ostc" ./cmd/ostc

    # Explicit modes also give correct permissions when cross-building on NTFS.
    name=OSTC-$version-linux-$arch.tar.gz
    archive="$scratch/bundle.tar"
    tar --owner=0 --group=0 --mode=0755 -cf "$archive" -C "$scratch" ostc-cli ostc
    tar --owner=0 --group=0 --mode=0644 -rf "$archive" README.md -C packaging THIRD_PARTY_NOTICES.txt
    gzip -n < "$archive" > "dist/$name"
    echo "dist/$name"
done
