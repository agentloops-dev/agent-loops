#!/bin/sh
# Runs the card-race model's checks and replays the daemon's real card races against it
# (#9309). Set TLA2TOOLS_JAR to a local copy of the pinned TLC release to skip the download,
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
    -run '^TestCard(Stop|TwoAnswers|Withdraw|LateAsk|StopFirst)Trace$' ./internal/agentsd >"$scratch/go.log" 2>&1 || go_status=$?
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
check "$scratch" Fixed CardRaces 0 "$passes"
check "$scratch" Current CardRaces 0 "$passes"
check "$scratch" Progress CardRaces 0 "$passes"
check "$scratch" LateAsk9724 CardRaces 12 'Invariant StoppedStaysStopped is violated'
check "$scratch" StopFirst9724 CardRaces 12 'Invariant StoppedAsksNothing is violated'
check "$scratch" StopGhost9725 CardRaces 12 'Invariant CardsGone is violated'
check "$scratch" Stop6367 CardRaces 12 'Invariant StoppedStaysStopped is violated'
check "$scratch" Twice6475 CardRaces 12 'Invariant OneAnswer is violated'
check "$scratch" Withdraw6832 CardRaces 12 'Invariant WithdrawnGone is violated'

# Each scenario's rows, in a folder of its own, as the module RecordedCardTrace.
recorded() {
    dir="$scratch/$1"
    mkdir -p "$dir"
    cp "$model"/*.tla "$dir/"
    {
        printf '%s\n' '---- MODULE RecordedCardTrace ----' 'Observed == <<'
        awk -v s="TLC row $1 " 'index($0, s) { sub("^.*" s, "    "); if (rows++) printf ",\n"; printf "%s", $0 }
             END { if (!rows) exit 1; printf "\n" }' "$scratch/go.log"
        printf '%s\n' '>>' '===='
    } >"$dir/RecordedCardTrace.tla"
}
# reach SCENARIO CONFIG N: the model reaches row N. stops SCENARIO CONFIG N: it cannot.
reach() {
    sed "s/Reach = 0/Reach = $3/" "$model/$2.cfg" >"$scratch/$1/$2.cfg"
    check "$scratch/$1" "$2" CardTrace 12 'Invariant NotReached is violated'
    grep -Fxq "/\\ step = $3" "$scratch/$1/$2.log"
}
stops() {
    sed "s/Reach = 0/Reach = $3/" "$model/$2.cfg" >"$scratch/$1/$2.cfg"
    check "$scratch/$1" "$2" CardTrace 0 "$passes"
}
rows() { grep -c '^    \[op' "$scratch/$1/RecordedCardTrace.tla"; }
# The row index of the first row with op $2.
at() { grep '^    \[op' "$scratch/$1/RecordedCardTrace.tla" | grep -n "op |-> \"$2\"" | head -1 | cut -d: -f1; }

for scenario in stop twice withdraw late first; do
    recorded "$scenario"
    # The model of the code on main admits every row.
    reach "$scenario" Trace "$(rows "$scenario")"
done
# Before #6378 the late wake set the stopped session running (#6367).
move=$(at stop move)
reach stop TraceStop6367 $((move - 1))
stops stop TraceStop6367 "$move"
# Before #6477 the second answer, between the first's take and its end, was a lost form's.
answer=$(at twice answer)
reach twice TraceTwice6475 $((answer - 1))
stops twice TraceTwice6475 "$answer"
# Before #6832 a withdraw before the form was held was lost, and the form stayed up.
down=$(at withdraw down)
reach withdraw TraceWithdraw6832 $((down - 1))
stops withdraw TraceWithdraw6832 "$down"
# Before #9724 the card said after the stopped turn's end set the session waiting on you.
show=$(at late show)
reach late TraceLateAsk9724 $((show - 1))
stops late TraceLateAsk9724 "$show"
# Before #9724 a permission asked after the stop went into l.pending and stayed there.
refuse=$(at first refuse)
reach first TraceLateAsk9724 $((refuse - 1))
stops first TraceLateAsk9724 "$refuse"
