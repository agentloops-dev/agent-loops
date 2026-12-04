#!/bin/sh
# Runs the session-status model's checks and replays the daemon's real records against it
# (#8229). Set TLA2TOOLS_JAR to a local copy of the pinned TLC release to skip the download;
# the checksum is checked either way.
set -eu
model=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$model/../../.." && pwd)
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT
trap 'exit 1' HUP INT TERM

jar="$scratch/tla2tools.jar"
if [ -n "${TLA2TOOLS_JAR:-}" ]; then
    cp "$TLA2TOOLS_JAR" "$jar"
else
    curl -fsSL https://github.com/tlaplus/tlaplus/releases/download/v1.7.1/tla2tools.jar -o "$jar"
fi
printf 'd532ba31aafe17afba1130f92410d9257454ff7393d1eb2fe032f0c07f352da5  %s\n' "$jar" | sha256sum -c 2>/dev/null ||
    printf 'd532ba31aafe17afba1130f92410d9257454ff7393d1eb2fe032f0c07f352da5  %s\n' "$jar" | shasum -a 256 -c

go_status=0
"$repo/Go/scripts/go.sh" test -count=1 -timeout=3m -v \
    -run '^TestSessionStatus(Lifecycle|Allowance|Restart)Trace$' ./internal/agentsd >"$scratch/go.log" 2>&1 || go_status=$?
cat "$scratch/go.log"
[ "$go_status" -eq 0 ] || exit "$go_status"

check() {
    dir=$1
    config=$2
    module=$3
    expected=$4
    message=$5
    status=0
    (cd "$dir" && java -XX:+UseParallelGC -cp "$jar" tlc2.TLC -workers 1 \
        -metadir "$config-states" -config "$config.cfg" "$module.tla") >"$dir/$config.log" 2>&1 || status=$?
    cat "$dir/$config.log"
    if [ "$status" -ne "$expected" ] || ! grep -Fq "$message" "$dir/$config.log"; then
        printf '%s expected exit %s and "%s", got exit %s\n' "$config" "$expected" "$message" "$status" >&2
        exit 1
    fi
}

cp "$model"/*.tla "$model"/*.cfg "$scratch/"
check "$scratch" Fixed SessionStatus 0 'Model checking completed. No error has been found.'
check "$scratch" Person SessionStatus 0 'Model checking completed. No error has been found.'
check "$scratch" Current SessionStatus 0 'Model checking completed. No error has been found.'
check "$scratch" Progress SessionStatus 0 'Model checking completed. No error has been found.'
check "$scratch" Card SessionStatus 12 'Invariant ShapeMatchesGroup is violated'
check "$scratch" Count SessionStatus 12 'Invariant OneGroup is violated'
check "$scratch" Broken SessionStatus 13 'Temporal properties were violated'

# Each recorded run: the model as the daemon is admits it (the last row is reached), and
# the model with the daemon's Group fixed stops at the row where the daemon differs.
for name in lifecycle allowance restart; do
    dir="$scratch/$name"
    mkdir "$dir"
    cp "$model/SessionStatus.tla" "$model/SessionTrace.tla" "$dir/"
    {
        printf '%s\n' '---- MODULE RecordedSessionTrace ----' 'Observed == <<'
        awk -v s="$name" '$0 ~ "TLC row " s " " { sub("^.*TLC row " s " ", "    "); if (rows++) printf ",\n"; printf "%s", $0 }
             END { if (!rows) exit 1; printf "\n" }' "$scratch/go.log"
        printf '%s\n' '>>' '===='
    } >"$dir/RecordedSessionTrace.tla"
    rows=$(grep -c '^    \[action' "$dir/RecordedSessionTrace.tla")
    sed "s/Reach = 0/Reach = $rows/" "$model/Trace.cfg" >"$dir/Trace.cfg"
    check "$dir" Trace SessionTrace 12 'Invariant NotReached is violated'
    grep -Fxq "/\\ step = $rows" "$dir/Trace.log"
done

# The allowance run: the daemon's Group says stopped for a chat that spent its allowance,
# the app's says Needs you (#8323). With the daemon's Group fixed the second row is out of reach.
dir="$scratch/allowance"
sed "s/Reach = 0/Reach = 1/" "$model/TraceFixed.cfg" >"$dir/TraceFixed.cfg"
check "$dir" TraceFixed SessionTrace 12 'Invariant NotReached is violated'
sed "s/Reach = 0/Reach = 2/" "$model/TraceFixed.cfg" >"$dir/TraceFixed.cfg"
check "$dir" TraceFixed SessionTrace 0 'Model checking completed. No error has been found.'
