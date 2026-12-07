#!/bin/sh
# Checks the session move and store handover models, and replays the two Go trace tests
# against them (#8043). Set TLA2TOOLS_JAR to a local copy of the pinned TLC release to skip
# the download; the checksum is checked either way. JAVA names the java to use.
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
printf 'd532ba31aafe17afba1130f92410d9257454ff7393d1eb2fe032f0c07f352da5  %s\n' "$jar" | shasum -a 256 -c

# record <test> <package> <module>: runs the Go test and writes its TLC rows as <module>.
record() {
    status=0
    "$repo/Go/scripts/go.sh" test -race -count=1 -timeout=3m -v -run "^$1\$" "./internal/$2" >"$scratch/$1.log" 2>&1 || status=$?
    cat "$scratch/$1.log"
    [ "$status" -eq 0 ] || exit "$status"
    {
        printf '%s\n' "---- MODULE $3 ----" 'Observed == <<'
        awk '/TLC row / { sub(/^.*TLC row /, "    "); if (rows++) printf ",\n"; printf "%s", $0 }
             END { if (!rows) exit 1; printf "\n" }' "$scratch/$1.log"
        printf '%s\n' '>>' '===='
    } >"$scratch/$3.tla"
}
record TestSessionMoveLostAnswerTrace agentsd RecordedMoveTrace
record TestControlMoveRestartTrace controlplane RecordedStoreTrace

cp "$model"/*.tla "$model"/*.cfg "$scratch/"
for trace in MoveTrace StoreTrace; do
    sed 's/InvalidControl = FALSE/InvalidControl = TRUE/' "$model/$trace.cfg" >"$scratch/${trace}Invalid.cfg"
done
cd "$scratch"

# check <config> <module> <exit> <message>: TLC must end with that exit and say that.
check() {
    status=0
    "$java" -XX:+UseParallelGC -cp "$jar" tlc2.TLC -workers 1 \
        -metadir "$1-states" -config "$1.cfg" "$2.tla" >"$1.log" 2>&1 || status=$?
    cat "$1.log"
    if [ "$status" -ne "$3" ] || ! grep -Fq "$4" "$1.log"; then
        printf '%s expected exit %s and "%s", got exit %s\n' "$1" "$3" "$4" "$status" >&2
        exit 1
    fi
}

ok='Model checking completed. No error has been found.'
check MoveFixed SessionMove 0 "$ok"
check MoveNeverLost SessionMove 0 "$ok"
check MoveCurrent SessionMove 12 'Invariant OneHome is violated'
check MoveRunsTwice SessionMove 12 'Invariant OneRunner is violated'
check MovePromptsNotRefused SessionMove 12 'Invariant OneRunnerWhileMoving is violated'
check MoveBroken SessionMove 12 'Invariant NeverLost is violated'
check StoreFixed StoreHandover 0 "$ok"
check StoreFixedSameAddress StoreHandover 0 "$ok"
check StoreCurrent StoreHandover 12 'Invariant OneServes is violated'
check StoreSameAddress StoreHandover 12 'Invariant OneServes is violated'
check StoreBroken StoreHandover 12 'Invariant NoLostWrite is violated'
check MoveTrace MoveTrace 0 "$ok"
check MoveTraceDefect MoveTrace 12 'Invariant OneHome is violated'
check MoveTraceInvalid MoveTrace 11 'Deadlock reached'
check StoreTrace StoreTrace 0 "$ok"
check StoreTraceDefect StoreTrace 12 'Invariant OneServes is violated'
check StoreTraceInvalid StoreTrace 11 'Deadlock reached'
