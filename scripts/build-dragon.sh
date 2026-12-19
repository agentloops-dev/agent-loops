#!/bin/zsh
# Build dragon, the command-line client (epic #6443), for the release's downloads (#6448):
# one tarball per system and architecture, with `dragon` and its alias `loops`.
#
#   scripts/build-dragon.sh VERSION OUT              build, sign with Developer ID, notarize
#   scripts/build-dragon.sh --dry-run VERSION OUT    build and sign ad hoc: no certificate,
#                                                   no notarization
#
# What it writes into OUT:
#   dragon-darwin-arm64-<version>.tar.gz   macOS on Apple silicon
#   dragon-darwin-amd64-<version>.tar.gz   macOS on Intel
#   dragon-linux-arm64-<version>.tar.gz    Linux, static
#   dragon-linux-amd64-<version>.tar.gz    Linux, static
#
# Go cross-compiles each one with cgo off (Go/scripts/go.sh): lease "build" first. The macOS
# programs are signed with the hardened runtime and notarized as one zip, so Gatekeeper lets
# a downloaded one run; a bare program has no ticket to staple, so Gatekeeper checks it on
# line. Notarizing needs ASC_KEY_ID, ASC_ISSUER_ID and ASC_KEY_PATH, as release-host.sh does.
# Dragon Rider.app carries its own dragon in Contents/Helpers (scripts/go-github-mcp.sh dragon).
set -euo pipefail

root=${0:A:h:h}
dry=0
[[ ${1:-} == --dry-run ]] && { dry=1; shift }
version=${1:?usage: build-dragon.sh [--dry-run] VERSION OUT}
out=${2:?usage: build-dragon.sh [--dry-run] VERSION OUT}
mkdir -p $out
out=${out:A}
work=$root/Go/out/dragon
rm -rf $work
mkdir -p $work

# The Google sign-in's OAuth client (#9935): build values, never in the repo. Unset, the
# build has no Google sign-in and the Connect step offers the other ways.
google_ldflags=""
if [ -n "${AGENTS_GOOGLE_OAUTH_CLIENT_ID:-}" ]; then
    google_ldflags=" -X github.com/agentloops-dev/agent-loops/Go/internal/provideroauth.GoogleClientID=$AGENTS_GOOGLE_OAUTH_CLIENT_ID -X github.com/agentloops-dev/agent-loops/Go/internal/provideroauth.GoogleClientSecret=${AGENTS_GOOGLE_OAUTH_CLIENT_SECRET:-}"
fi

for goos goarch in darwin arm64 darwin amd64 linux arm64 linux amd64; do
    print "building dragon for $goos-$goarch…"
    mkdir -p $work/$goos-$goarch
    CGO_ENABLED=0 GOOS=$goos GOARCH=$goarch $root/Go/scripts/go.sh build -trimpath \
        -ldflags "-s -w -X github.com/agentloops-dev/agent-loops/Go/internal/buildinfo.Version=$version$google_ldflags" \
        -o out/dragon/$goos-$goarch/dragon ./cmd/dragon
done

for goarch in arm64 amd64; do
    if (( dry )); then
        codesign --force --options runtime --identifier loops --sign - $work/darwin-$goarch/dragon
    else
        codesign --force --options runtime --identifier loops --timestamp --sign "Developer ID Application" \
            $work/darwin-$goarch/dragon
    fi
    codesign --verify --strict $work/darwin-$goarch/dragon
done

if (( ! dry )); then
    : ${ASC_KEY_ID:?} ${ASC_ISSUER_ID:?} ${ASC_KEY_PATH:?}
    zip=$work/dragon-darwin.zip
    (cd $work && zip -qr $zip darwin-arm64 darwin-amd64)
    print "notarizing dragon…"
    xcrun notarytool submit $zip --key $ASC_KEY_PATH --key-id $ASC_KEY_ID \
        --issuer $ASC_ISSUER_ID --wait --timeout 30m
    rm -f $zip
fi

for goos goarch in darwin arm64 darwin amd64 linux arm64 linux amd64; do
    ln -s dragon $work/$goos-$goarch/loops
    tar -czf $out/dragon-$goos-$goarch-$version.tar.gz -C $work/$goos-$goarch dragon loops
done
print "wrote dragon $version for macOS and Linux (arm64, amd64) into $out"
