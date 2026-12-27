#!/bin/sh
# The performance check (#225): the tests marked `.perfBudget`, on their own, held to
# their wall-clock budgets with AGENTS_RUN_PERF=1, and the Go tests in GO_PERF_TESTS, with
# AGENTS_RUN_PERF=1 and no -race (#5911). Every other run of these tests (a plain
# `swift test`, CI, Nx's agentskit, codetext and go tests) asserts what they
# compute and prints the time, but holds no budget, because a budget measured beside
# three builds, or under -race, measures the load.
#
# Run it on a quiet Mac, nothing else building:
#   scripts/perf-tests.sh             both packages
#   scripts/perf-tests.sh --filter    print each package's filter and run nothing
# CI runs it from the perf job in .github/workflows/slow-tests.yml.
set -eu
cd "$(dirname "$0")/.."
filter() {
    grep -rhoE '@Test\(\.perfBudget[^)]*\)( @[A-Za-z]+)* func [A-Za-z0-9_]+' "$1/Tests" \
        | sed -E 's/.* func //' | sort -u | sed 's/$/\\(/' | paste -sd'|' -
}
status=0
for package in Packages/AgentsKit Packages/CodeText; do
    f=$(filter "$package")
    [ -n "$f" ] || continue
    if [ "${1:-}" = --filter ]; then echo "$package $f"; continue; fi
    echo "perf-tests: $package" >&2
    # One at a time, so the budgets do not compete with each other; CodeText in release,
    # where its first-screen budget is compiled in.
    config=
    [ "$package" != Packages/CodeText ] || config="-c release -Xswiftc -enable-testing"
    # shellcheck disable=SC2086
    AGENTS_RUN_PERF=1 swift test --package-path "$package" $config --no-parallel --filter "$f" || status=1
done
# The Go tests that hold a wall-clock budget in a perf run: package and -run pattern, one a
# line. None since SCIM went (#10656).
GO_PERF_TESTS=""
echo "$GO_PERF_TESTS" | while read -r pkg run; do
    [ -n "$pkg" ] || continue
    if [ "${1:-}" = --filter ]; then echo "Go $pkg $run"; continue; fi
    echo "perf-tests: Go $pkg" >&2
    AGENTS_RUN_PERF=1 Go/scripts/go.sh test -count=1 -p 1 -run "$run" "$pkg" || exit 1
done || status=1
exit $status
