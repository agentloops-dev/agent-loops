#!/bin/sh
# Runs the event-wait model's checks and its Go traces with the pinned TLC (#8040).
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
    -run '^TestEventWait(Race|Restart)Trace$' ./internal/agentsd >"$scratch/go.log" 2>&1 || go_status=$?
cat "$scratch/go.log"
[ "$go_status" -eq 0 ] || exit "$go_status"

check() {
    dir=$1
    config=$2
    module=$3
    expected=$4
    message=$5
    status=0
    (cd "$dir" && time java -XX:+UseParallelGC -cp "$jar" tlc2.TLC -workers 1 \
        -metadir "$config-states" -config "$config.cfg" "$module.tla") >"$dir/$config.log" 2>&1 || status=$?
    cat "$dir/$config.log"
    if [ "$status" -ne "$expected" ] || ! grep -Fq "$message" "$dir/$config.log"; then
        printf '%s expected exit %s and "%s", got exit %s\n' "$config" "$expected" "$message" "$status" >&2
        exit 1
    fi
}

cp "$model"/*.tla "$model"/*.cfg "$scratch/"
check "$scratch" Faithful EventWaits 0 'Model checking completed. No error has been found.'
check "$scratch" Race EventWaits 0 'Model checking completed. No error has been found.'
check "$scratch" Progress EventWaits 13 'Temporal properties were violated'
check "$scratch" Fixed EventWaits 0 'Model checking completed. No error has been found.'
check "$scratch" FixedProgress EventWaits 0 'Model checking completed. No error has been found.'
check "$scratch" Broken EventWaits 12 'Invariant AtMostOneWake is violated'

# Each recorded run: the model as Go is admits it; the fixed model stops at the step
# where Go differs from the fix, or admits it too (0) once Go has that fix.
for scenario in race:0 restart:0; do
    name=${scenario%%:*}
    stop=${scenario#*:}
    dir="$scratch/$name"
    mkdir "$dir"
    cp "$model/EventWaits.tla" "$model/EventTrace.tla" "$model/Trace.cfg" "$model/TraceFixed.cfg" "$dir/"
    {
        printf '%s\n' '---- MODULE RecordedEventTrace ----' 'Observed == <<'
        awk -v s="$name" '$0 ~ "TLC row " s " " { sub("^.*TLC row " s " ", "    "); if (rows++) printf ",\n"; printf "%s", $0 }
             END { if (!rows) exit 1; printf "\n" }' "$scratch/go.log"
        printf '%s\n' '>>' '===='
    } >"$dir/RecordedEventTrace.tla"
    check "$dir" Trace EventTrace 0 'Model checking completed. No error has been found.'
    if [ "$stop" -eq 0 ]; then
        check "$dir" TraceFixed EventTrace 0 'Model checking completed. No error has been found.'
    else
        check "$dir" TraceFixed EventTrace 11 'Deadlock reached'
        grep -Fxq "/\\ step = $((stop - 1))" "$dir/TraceFixed.log"
    fi
done
