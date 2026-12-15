#!/bin/sh
# Runs the held-trigger model's checks and replays the daemon's real workflow histories against
# it (#9310). Set TLA2TOOLS_JAR to a local copy of the pinned TLC release to skip the download,
# and JAVA to a java other than the one on PATH; the checksum is checked either way.
set -eu
model=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$model/../../.." && pwd)
java=${JAVA:-java}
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
    -run '^TestWorkflow(HeldApproval|RunNowOff)Trace$' ./internal/agentsd >"$scratch/go.log" 2>&1 || go_status=$?
cat "$scratch/go.log"
[ "$go_status" -eq 0 ] || exit "$go_status"

check() {
    dir=$1
    config=$2
    module=$3
    expected=$4
    message=$5
    states=$(mktemp -d "$dir/$config-states.XXXXXX")
    status=0
    (cd "$dir" && "$java" -XX:+UseParallelGC -cp "$jar" tlc2.TLC -workers 1 \
        -metadir "$states" -config "$config.cfg" "$module.tla") >"$dir/$config.log" 2>&1 || status=$?
    cat "$dir/$config.log"
    if [ "$status" -ne "$expected" ] || ! grep -Fq "$message" "$dir/$config.log"; then
        printf '%s expected exit %s and "%s", got exit %s\n' "$config" "$expected" "$message" "$status" >&2
        exit 1
    fi
}

passes='Model checking completed. No error has been found.'
cp "$model"/*.tla "$model"/*.cfg "$scratch/"
check "$scratch" Fixed HeldTriggers 0 "$passes"
check "$scratch" Current HeldTriggers 0 "$passes"
check "$scratch" Progress HeldTriggers 0 "$passes"
check "$scratch" Lost6035 HeldTriggers 12 'Invariant HeldNotLost is violated'
check "$scratch" Pause7896 HeldTriggers 12 'Invariant RunNowKeepsOff is violated'
check "$scratch" EditRace9727 HeldTriggers 12 'Invariant HeldKept is violated'
check "$scratch" RestartRace9727 HeldTriggers 12 'Invariant HeldKept is violated'
check "$scratch" CurrentProgress HeldTriggers 13 'Temporal properties were violated'

# Each scenario's rows, in a folder of its own, as the module RecordedWorkflowTrace.
recorded() {
    dir="$scratch/$1"
    mkdir -p "$dir"
    cp "$model"/*.tla "$dir/"
    {
        printf '%s\n' '---- MODULE RecordedWorkflowTrace ----' 'Observed == <<'
        awk -v s="TLC row $1 " 'index($0, s) { sub("^.*" s, "    "); if (rows++) printf ",\n"; printf "%s", $0 }
             END { if (!rows) exit 1; printf "\n" }' "$scratch/go.log"
        printf '%s\n' '>>' '===='
    } >"$dir/RecordedWorkflowTrace.tla"
}
# reach SCENARIO CONFIG N: the model reaches row N. stops SCENARIO CONFIG N: it cannot.
reach() {
    sed "s/Reach = 0/Reach = $3/" "$model/$2.cfg" >"$scratch/$1/$2.cfg"
    check "$scratch/$1" "$2" WorkflowTrace 12 'Invariant NotReached is violated'
    grep -Fxq "/\\ step = $3" "$scratch/$1/$2.log"
}
stops() {
    sed "s/Reach = 0/Reach = $3/" "$model/$2.cfg" >"$scratch/$1/$2.cfg"
    check "$scratch/$1" "$2" WorkflowTrace 0 "$passes"
}
rows() { grep -c '^    \[op' "$scratch/$1/RecordedWorkflowTrace.tla"; }
# The row index of the first row with op $2.
at() { grep '^    \[op' "$scratch/$1/RecordedWorkflowTrace.tla" | grep -n "op |-> \"$2\"" | head -1 | cut -d: -f1; }

for scenario in held pause; do
    recorded "$scenario"
    # The model of the code on main admits every row.
    reach "$scenario" Trace "$(rows "$scenario")"
done
# Before #6104 a tick let go of the held fire while the file awaited approval (#6035).
tick=$(at held tick)
reach held TraceLost6035 $((tick - 1))
stops held TraceLost6035 "$tick"
# Before #7896 the off check ended a Run Now begun with triggers off (#7884).
offcheck=$(at pause offcheck)
reach pause TracePause7896 $((offcheck - 1))
stops pause TracePause7896 "$offcheck"
