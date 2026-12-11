#!/bin/sh
# Checks the lane model and replays the Go test's lane runs (#8039). Set TLA2TOOLS_JAR to a local
# copy of the pinned TLC release to skip the download; the checksum is checked either way.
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
printf 'd532ba31aafe17afba1130f92410d9257454ff7393d1eb2fe032f0c07f352da5  %s\n' "$jar" | shasum -a 256 -c

go_status=0
"$repo/Go/scripts/go.sh" test -race -count=1 -timeout=3m -v \
    -run '^TestAutopilotLaneLimitTrace$' ./internal/agentsd >"$scratch/go.log" 2>&1 || go_status=$?
cat "$scratch/go.log"
[ "$go_status" -eq 0 ] || exit "$go_status"
{
    printf '%s\n' '---- MODULE RecordedLaneTrace ----' 'Observed == <<' \
        '    [run |-> 0, lanes |-> 0, counted |-> 0, limit |-> 3],'
    awk '/TLC row / { sub(/^.*TLC row /, "    "); if (rows++) printf ",\n"; printf "%s", $0 }
         END { if (!rows) exit 1; printf "\n" }' "$scratch/go.log"
    printf '%s\n' '>>' '===='
} >"$scratch/RecordedLaneTrace.tla"

cp "$model"/*.tla "$model"/*.cfg "$scratch/"
rm -f "$scratch/RecordedLaneTrace.tla.orig"
cd "$scratch"

check() {
    config=$1
    module=$2
    expected=$3
    message=$4
    status=0
    java -XX:+UseParallelGC -cp "$jar" tlc2.TLC -workers 1 \
        -metadir "$config-states" -config "$config.cfg" "$module.tla" >"$config.log" 2>&1 || status=$?
    cat "$config.log"
    if [ "$status" -ne "$expected" ] || ! grep -Fq "$message" "$config.log"; then
        printf '%s expected exit %s and "%s", got exit %s\n' "$config" "$expected" "$message" "$status" >&2
        exit 1
    fi
}

ok='Model checking completed. No error has been found.'
check Fixed AutopilotLane 0 "$ok"
check Progress AutopilotLane 0 "$ok"
check Current AutopilotLane 0 "$ok"
check OwnLanes AutopilotLane 12 'Invariant LimitHolds is violated'
check Race AutopilotLane 12 'Invariant LimitHolds is violated'
check Pause AutopilotLane 13 'Temporal properties were violated'
check Status AutopilotLane 13 'Temporal properties were violated'
check Broken AutopilotLane 12 'Invariant NoDoubleStart is violated'

# The Go that counts Autopilot's own lanes (#8110) is a run of the model with the limit counted:
# the three runs that started a lane are admitted, and the fourth, which started none, is refused
# (it is no row). The same model rejects a fourth lane, as the old Go started one.
check Trace LaneTrace 0 "$ok"
rows=$(grep -c '^    \[run' "$scratch/RecordedLaneTrace.tla")
sed '$d' "$scratch/RecordedLaneTrace.tla" | sed '$d' >"$scratch/Extra.tmp"
{ cat "$scratch/Extra.tmp"; printf '    ,[run |-> 4, lanes |-> 4, counted |-> 4, limit |-> 3]\n>>\n====\n'; } >"$scratch/RecordedLaneTrace.tla"
check TraceFixed LaneTrace 11 'Deadlock reached'
grep -Fxq "/\\ step = $((rows))" TraceFixed.log
