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

# record TEST MODULE runs one Go trace test and writes its rows as MODULE.
record() {
    go_status=0
    time "$repo/Go/scripts/go.sh" test -race -count=1 -timeout=2m -v \
        -run "^$1\$" ./internal/agentsd >"$scratch/$1.log" 2>&1 || go_status=$?
    cat "$scratch/$1.log"
    [ "$go_status" -eq 0 ] || exit "$go_status"
    {
        printf '%s\n' "---- MODULE $2 ----" 'Observed == <<'
        awk '/TLC row / { sub(/^.*TLC row /, "    "); if (rows++) printf ",\n"; printf "%s", $0 }
             END { if (!rows) exit 1; printf "\n" }' "$scratch/$1.log"
        printf '%s\n' '>>' '===='
    } >"$scratch/$2.tla"
}
record TestLeaseRecoveryTrace RecordedLeaseTrace
record TestLeaseQueueTrace RecordedQueueTrace

cp "$model"/*.tla "$model"/*.cfg "$scratch/"
sed 's/InvalidControl = FALSE/InvalidControl = TRUE/' "$model/Trace.cfg" >"$scratch/Invalid.cfg"
sed 's/InvalidControl = FALSE/InvalidControl = TRUE/' "$model/QueueTrace.cfg" >"$scratch/QueueInvalid.cfg"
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

# Faithful finds a resume prompt lost when the daemon stops after the queue
# takes it and before the agent is written Running (#8161).
# Swap its expectation for exit 0 when that bug is fixed.
check Faithful LeaseHandoff 12 'Invariant NoSilentExpiry is violated'
grep -q 'TakePrompt' Faithful.log && grep -q '<Crash' Faithful.log
check Broken LeaseHandoff 12 'Invariant NoSilentExpiry is violated'
check Trace LeaseTrace 0 'Model checking completed. No error has been found.'
check Invalid LeaseTrace 11 'Deadlock reached'
grep -Fxq '/\ step = 6' Invalid.log

# The lease queue (#8041). QueueFaithful is the Go code as it is: it finds
# the lost lease timer after a restart (#8160). Swap its expectation
# for exit 0 when that bug is fixed and ArmTimerOnLoad describes Go.
check QueueFaithful LeaseQueue 13 'Temporal properties were violated'
check QueueFixed LeaseQueue 0 'Model checking completed. No error has been found.'
check QueueBrokenExtend LeaseQueue 13 'Temporal properties were violated'
check QueueBrokenOrder LeaseQueue 12 'Invariant InOrder is violated'
check QueueBrokenPlaces LeaseQueue 12 'Invariant WithinPlaces is violated'
check QueueTrace QueueTrace 0 'Model checking completed. No error has been found.'
check QueueInvalid QueueTrace 11 'Deadlock reached'
grep -Fxq '/\ step = 15' QueueInvalid.log
