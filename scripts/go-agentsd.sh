#!/bin/sh
# The Go agentsd (#1138), which Agents Host carries as Contents/Helpers/agentsd: what
# Agents Host's build runs first. Builds Go/out/helpers/agentsd, for both Mac architectures,
# when a Go source is newer than it. With no Go here the build fails: since #1314 there is no Swift one to fall back on. As go-control.sh.
#
#   scripts/go-agentsd.sh            build it if stale
#   scripts/go-agentsd.sh --force    build it whatever
#   scripts/go-agentsd.sh --carry    Agents Host's build, after its phases: copy it into the
#                                    app's Contents/Helpers and sign it
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
out="$root/Go/out/helpers/agentsd"
# An Xcode script phase has a bare PATH: look where Go is usually installed too.
PATH="$PATH:/opt/homebrew/bin:/usr/local/bin:/usr/local/go/bin"

if [ "${1:-}" = --carry ]; then
	helpers="$TARGET_BUILD_DIR/$WRAPPER_NAME/Contents/Helpers"
	if [ ! -x "$out" ]; then
		echo "error: go-agentsd.sh: no $out to carry" >&2
		exit 1
	fi
	mkdir -p "$helpers"
	ditto "$out" "$helpers/agentsd"
	flags="--force --options runtime"
	[ "${CONFIGURATION:-Debug}" = Debug ] || flags="$flags --timestamp"
	# Signed with the identifier agentsd, so the callers' signature check
	# (CallerSignature: "agentsd" is an agent's own) and the window's take it as that, and
	# with the app group the window shares, where it listens for it (#1118).
	# shellcheck disable=SC2086
	codesign $flags --identifier agentsd --entitlements "$root/Host/agentsd.entitlements" \
		--sign "${EXPANDED_CODE_SIGN_IDENTITY:--}" "$helpers/agentsd"
	exit 0
fi

# Use the archive version when set. Development builds use the Git version.
version=${AGENTS_MARKETING_VERSION:-$("$root/scripts/version.sh" 2>/dev/null || echo 0.0.0-dev)}
if [ "${1:-}" != --force ] && [ -x "$out" ] &&
	[ "$(cat "$out.version" 2>/dev/null)" = "$version" ] &&
	[ -z "$(find "$root/Go" -name '*.go' -newer "$out" 2>/dev/null | head -1)" ] &&
	[ ! "$root/Go/go.mod" -nt "$out" ] && [ ! "$root/Go/go.sum" -nt "$out" ]; then
	exit 0
fi

if ! command -v go >/dev/null 2>&1; then
	echo "error: go-agentsd.sh: no Go here, so Agents Host would carry no agentsd: brew install go." >&2
	exit 1
fi

# The Google sign-in's OAuth client (#9935): build values, never in the repo. Unset, the
# build has no Google sign-in and the Connect step offers the other ways.
google_ldflags=""
if [ -n "${AGENTS_GOOGLE_OAUTH_CLIENT_ID:-}" ]; then
	google_ldflags=" -X github.com/agentloops-dev/agent-loops/Go/internal/provideroauth.GoogleClientID=$AGENTS_GOOGLE_OAUTH_CLIENT_ID -X github.com/agentloops-dev/agent-loops/Go/internal/provideroauth.GoogleClientSecret=${AGENTS_GOOGLE_OAUTH_CLIENT_SECRET:-}"
fi

mkdir -p "$root/Go/out/helpers"
tmp=$(mktemp -d "$root/Go/out/helpers/.build.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
# Both architectures at once (CI speed check, 2026-12-25): one after the other they took about
# 2.5 minutes of every Mac build in CI once main's Go cache was a few hours old, and Go's own
# compile of a package chain leaves cores idle that the other architecture can use. go.sh keeps
# each run's TMPDIR apart (its key is the arguments, which differ in -o), and Go's build cache
# takes concurrent writers.
pids=
for arch in arm64 amd64; do
	GOOS=darwin GOARCH=$arch "$root/Go/scripts/go.sh" build -trimpath \
		-ldflags "-s -w -X github.com/agentloops-dev/agent-loops/Go/internal/buildinfo.Version=$version$google_ldflags" \
		-o "out/helpers/$(basename "$tmp")/agentsd-$arch" ./cmd/agentsd &
	pids="$pids $!:$arch"
done
failed=
for job in $pids; do
	wait "${job%%:*}" || failed="$failed ${job#*:}"
done
if [ -n "$failed" ]; then
	echo "error: go-agentsd.sh: agentsd did not build for$failed." >&2
	exit 1
fi
lipo -create -output "$tmp/agentsd" "$tmp/agentsd-arm64" "$tmp/agentsd-amd64"
chmod 755 "$tmp/agentsd"
printf '%s\n' "$version" > "$tmp/version"
mv -f "$tmp/agentsd" "$out"
mv -f "$tmp/version" "$out.version"
