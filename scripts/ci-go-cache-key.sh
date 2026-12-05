#!/usr/bin/env bash
# Write the Go build cache's key prefix as `prefix=<family>-<os>-<modules>-<window>` to
# $GITHUB_OUTPUT (#8261).
#
# The window is the UTC day and its 4-hour part, not a hash of the Go files. With the hash, every
# push to main that changed Go saved new Go caches (go-race on Linux and macOS, go-apps: about
# 4 GB), and the repository's 10 GB of caches turned over in about 90 minutes. A Go cache that no
# job read for 20 minutes was then evicted, the next runs compiled and tested from nothing, and
# the `go` job ran out of its 20 minutes on a change to internal/controlplane. With the window,
# main saves each family at most once in 4 hours (again after a part, #5704). Go's caches are
# content-addressed, so a restore from earlier in the window is only a little less warm.
#
# Usage: bash scripts/ci-go-cache-key.sh <family> <hash of go.mod and go.sum>
#   env: RUNNER_OS (set by the runner)
set -euo pipefail

family=${1:?family required (go-race or go-apps)}
modules=${2:?hash of Go/go.mod and Go/go.sum required}
: "${RUNNER_OS:?RUNNER_OS is not set}"

hours=4
hour=$(date -u +%H)
window="$(date -u +%Y%m%d)-$((10#$hour / hours))"
echo "prefix=$family-$RUNNER_OS-$modules-$window" >> "${GITHUB_OUTPUT:-/dev/stdout}"
