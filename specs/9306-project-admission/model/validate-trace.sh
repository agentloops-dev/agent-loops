#!/bin/sh
# Runs the project admission model's checks and replays the ledger's real records against
# it (#9306). Set TLA2TOOLS_JAR to a local copy of the pinned TLC release to skip the
# download, and JAVA to a java other than the one on PATH; the checksum is checked either way.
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
    -run '^TestProjectAdmissionTrace$' ./internal/sessionadmission >"$scratch/go.log" 2>&1 || go_status=$?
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
check "$scratch" Fixed ProjectAdmission 0 "$passes"
check "$scratch" Current ProjectAdmission 0 "$passes"
check "$scratch" Progress ProjectAdmission 0 "$passes"
check "$scratch" LostCommit ProjectAdmission 12 'Invariant PlacesHeld is violated'
check "$scratch" CancelAfterCommit ProjectAdmission 12 'Invariant CancelHolds is violated'
check "$scratch" StaleRetry ProjectAdmission 13 'Temporal properties were violated'
check "$scratch" Receipts ProjectAdmission 13 'Temporal properties were violated'
check "$scratch" NoOverrideCount ProjectAdmission 12 'Invariant AgentStartsInTotal is violated'

# The record after each ledger call, as rows of the model.
{
    printf '%s\n' '---- MODULE RecordedAdmissionTrace ----' 'Observed == <<'
    awk '$0 ~ "TLC row admission " { sub("^.*TLC row admission ", "    "); if (rows++) printf ",\n"; printf "%s", $0 }
         END { if (!rows) exit 1; printf "\n" }' "$scratch/go.log"
    printf '%s\n' '>>' '===='
} >"$scratch/RecordedAdmissionTrace.tla"
rows=$(grep -c '^    \[op' "$scratch/RecordedAdmissionTrace.tla")

# reach CONFIG N: the model reaches row N. stops CONFIG N: it cannot reach row N.
reach() {
    sed "s/Reach = 0/Reach = $2/" "$model/$1.cfg" >"$scratch/$1.cfg"
    check "$scratch" "$1" AdmissionTrace 12 'Invariant NotReached is violated'
    grep -Fxq "/\\ step = $2" "$scratch/$1.log"
}
stops() {
    sed "s/Reach = 0/Reach = $2/" "$model/$1.cfg" >"$scratch/$1.cfg"
    check "$scratch" "$1" AdmissionTrace 0 "$passes"
}
# The row index where each faulty model must stop.
at() { grep -n "$1" "$scratch/RecordedAdmissionTrace.tla" | grep '\[op' | head -1 | cut -d: -f1 | awk '{ print $1 - 2 }'; }

# The model of the code on main admits every row.
reach Trace "$rows"
# Before #8800 (#8784) a person's claim did not count: the agent's start at the total is admitted.
refused=$(at 'tok |-> 4, res |-> "refused"')
reach TraceNoOverrideCount $((refused - 1))
stops TraceNoOverrideCount "$refused"
# Before #8356 a wake wrote a receipt in the window.
wake=$(at 'op |-> "wake"')
reach TraceReceipts $((wake - 1))
stops TraceReceipts "$wake"
# With the fix for the cancel after a lost commit, the claim would go: the code keeps it.
cancel=$(at 'op |-> "cancel", tok |-> 5')
reach TraceCancelFix $((cancel - 1))
stops TraceCancelFix "$cancel"
