#!/bin/sh
set -eu
model=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$model/../../.." && pwd)
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
trap 'exit 1' HUP INT TERM

# Check both downloaded and supplied jars against the same release.
jar="$scratch/tla2tools.jar"
if [ -n "${TLA2TOOLS_JAR:-}" ]; then
    cp "$TLA2TOOLS_JAR" "$jar"
else
    curl -fsSL https://github.com/tlaplus/tlaplus/releases/download/v1.7.1/tla2tools.jar -o "$jar"
fi
printf 'd532ba31aafe17afba1130f92410d9257454ff7393d1eb2fe032f0c07f352da5  %s\n' "$jar" | shasum -a 256 -c

go_status=0
time "$repo/Go/scripts/go.sh" test -race -count=1 -timeout=2m -v \
    -run '^TestLeaseRecoveryTrace$' ./internal/agentsd >"$scratch/go.log" 2>&1 || go_status=$?
cat "$scratch/go.log"
[ "$go_status" -eq 0 ] || exit "$go_status"
{
    printf '%s\n' '---- MODULE RecordedLeaseTrace ----' 'Observed == <<'
    awk '/TLC row / { sub(/^.*TLC row /, "    "); if (rows++) printf ",\n"; printf "%s", $0 }
         END { if (!rows) exit 1; printf "\n" }' "$scratch/go.log"
    printf '%s\n' '>>' '===='
} >"$scratch/RecordedLeaseTrace.tla"

cp "$model/LeaseHandoff.tla" "$model/LeaseTrace.tla" "$model/Faithful.cfg" "$model/Broken.cfg" "$model/Trace.cfg" "$scratch/"
sed 's/InvalidControl = FALSE/InvalidControl = TRUE/' "$model/Trace.cfg" >"$scratch/Invalid.cfg"
cd "$scratch"

check() {
    config=$1
    module=$2
    expected=$3
    message=$4
    status=0
    time java -XX:+UseParallelGC -cp "$jar" tlc2.TLC -workers 1 \
        -metadir "$config-states" -config "$config.cfg" "$module.tla" >"$config.log" 2>&1 || status=$?
    cat "$config.log"
    if [ "$status" -ne "$expected" ] || ! grep -Fq "$message" "$config.log"; then
        printf '%s expected exit %s and "%s", got exit %s\n' "$config" "$expected" "$message" "$status" >&2
        exit 1
    fi
}

check Faithful LeaseHandoff 0 'Model checking completed. No error has been found.'
check Broken LeaseHandoff 12 'Invariant NoSilentExpiry is violated'
check Trace LeaseTrace 0 'Model checking completed. No error has been found.'
check Invalid LeaseTrace 11 'Deadlock reached'
grep -Fxq '/\ step = 6' Invalid.log
