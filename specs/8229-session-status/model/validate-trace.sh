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
    -run '^TestSessionStatus(Lifecycle|Allowance|Restart|LateCycle|ArchiveRace)Trace$' ./internal/agentsd >"$scratch/go.log" 2>&1 || go_status=$?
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
    (cd "$dir" && java -XX:+UseParallelGC -cp "$jar" tlc2.TLC -workers 1 \
        -metadir "$states" -config "$config.cfg" "$module.tla") >"$dir/$config.log" 2>&1 || status=$?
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

# Turn ownership (#9308): the code with the two fixes the model checks passes; the code as it
# is keeps its finding (#9721), and its #9722 fix passes on its own; the bugs before #9722,
# #9102 and #8395 are found.
check "$scratch" TurnsFixed TurnOwnership 0 'Model checking completed. No error has been found.'
check "$scratch" TurnsCurrent TurnOwnership 0 'Model checking completed. No error has been found.'
check "$scratch" StopCancel TurnOwnership 12 'Invariant OldCallbackHarmless is violated'
check "$scratch" LateYields TurnOwnership 0 'Model checking completed. No error has been found.'
check "$scratch" LateDefer TurnOwnership 12 'Invariant RuntimeTurnKept is violated'
check "$scratch" Late9091 TurnOwnership 12 'Invariant RuntimeTurnKept is violated'
check "$scratch" Archive8388 TurnOwnership 13 'Action property ArchivedStays is violated'

# Each recorded run becomes a module of rows. The model with the #8323 fix must reach the
# last row of each run of a session's record.
for name in lifecycle allowance restart late archive; do
    dir="$scratch/$name"
    mkdir "$dir"
    cp "$model/SessionStatus.tla" "$model/SessionTrace.tla" "$model/TurnOwnership.tla" "$model/TurnTrace.tla" "$dir/"
    {
        printf '%s\n' '---- MODULE RecordedSessionTrace ----' 'Observed == <<'
        awk -v s="$name" '$0 ~ "TLC row " s " " { sub("^.*TLC row " s " ", "    "); if (rows++) printf ",\n"; printf "%s", $0 }
             END { if (!rows) exit 1; printf "\n" }' "$scratch/go.log"
        printf '%s\n' '>>' '===='
    } >"$dir/RecordedSessionTrace.tla"
done

reach() { # dir config module row: the model reaches the row
    sed "s/Reach = 0/Reach = $4/" "$model/$2.cfg" >"$1/$2.cfg"
    check "$1" "$2" "$3" 12 'Invariant NotReached is violated'
    grep -Fxq "/\\ step = $4" "$1/$2.log"
}
refuse() { # dir config module row: the model cannot reach the row
    sed "s/Reach = 0/Reach = $4/" "$model/$2.cfg" >"$1/$2.cfg"
    check "$1" "$2" "$3" 0 'Model checking completed. No error has been found.'
}
rows() { grep -c '^    \[action' "$scratch/$1/RecordedSessionTrace.tla"; }

for name in lifecycle allowance restart; do
    reach "$scratch/$name" TraceFixed SessionTrace "$(rows "$name")"
done

# Who has the turn (#9308): the daemon's model reaches the last row of each run with a race.
for name in late archive; do
    reach "$scratch/$name" TurnTrace TurnTrace "$(rows "$name")"
done
# Before #9102 the late cycle's run is still admitted: the order inside the answer gate is not
# seen by a test (README). Before #8395 the archive's run is rejected at its last row: the turn
# goes running and the session leaves the archive.
reach "$scratch/late" TurnTraceLate9091 TurnTrace "$(rows late)"
reach "$scratch/archive" TurnTraceArchive8388 TurnTrace 3
refuse "$scratch/archive" TurnTraceArchive8388 TurnTrace 4

# The model before #8323 must admit the first row and reject the spent-allowance row.
dir="$scratch/allowance"
sed "s/Reach = 0/Reach = 1/" "$model/Trace.cfg" >"$dir/Trace.cfg"
check "$dir" Trace SessionTrace 12 'Invariant NotReached is violated'
sed "s/Reach = 0/Reach = 2/" "$model/Trace.cfg" >"$dir/Trace.cfg"
check "$dir" Trace SessionTrace 0 'Model checking completed. No error has been found.'
