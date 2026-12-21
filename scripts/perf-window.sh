#!/bin/bash
# Time the window on a scratch root, against budgets (073): cold start to the first frame
# and to the first list, and chat opens, read from the window's own `perf` log lines
# (App/Sources/Perf.swift). Exits 1 if a median is over its budget.
#
#   scripts/perf-window.sh SLUG [PROJECT CHAT [PROJECT CHAT…]]
#
# SLUG is a root started by the run-app skill's launch.sh (/tmp/run-SLUG), its window
# already paired once. The window is quit by its pid and opened again behind whatever is
# in front (`open -g`); nothing is clicked or typed. Chat opens select sidebar rows through
# the window's walk socket (walk.py, #1172), in its own process, so a locked screen does not
# stop them (#5427): the AX server shows only the menu bar then. The walk socket is in a
# Debug build only; with CONFIG=Live only the cold start is timed.
# PROJECT is the project name in Open Project, and CHAT is a session title in its sidebar
# (its row reads "CHAT, <state>").
# Open the project windows first, then select the sessions in order three times.
set -euo pipefail
usage='usage: perf-window.sh SLUG [PROJECT CHAT [PROJECT CHAT…]]'
SLUG=${1:?$usage}
shift
if (( $# % 2 )); then echo "$usage" >&2; exit 2; fi
REPO="$(cd "$(dirname "$0")/.." && pwd)"
# CONFIG=Live times ship-app's optimised build (#220), launched with launch.sh --config Live.
APP="$REPO/build/DD/Build/Products/${CONFIG:-Debug}/Dragon Rider.app"
walk() { python3 "$REPO/.agents/skills/run-app/scripts/walk.py" "/tmp/run-$SLUG" "$@"; }
WORK="${TMPDIR:-/tmp}/perf-window-$SLUG"
mkdir -p "$WORK"
# winwait PID T0: milliseconds from T0 until PID has a window on screen.
if [ ! -x "$WORK/winwait" ]; then
  cat >"$WORK/winwait.swift" <<'SWIFT'
import CoreGraphics
import Foundation
let pid = Int32(CommandLine.arguments[1])!
let t0 = Double(CommandLine.arguments[2])!
while Date().timeIntervalSince1970 - t0 < 30 {
    let list = CGWindowListCopyWindowInfo([.optionAll], kCGNullWindowID) as? [[String: Any]] ?? []
    for w in list where (w[kCGWindowOwnerPID as String] as? Int32) == pid {
        if let b = w[kCGWindowBounds as String] as? [String: Double], (b["Width"] ?? 0) > 300,
           (w[kCGWindowLayer as String] as? Int) == 0 {
            print(String(format: "%.0f", (Date().timeIntervalSince1970 - t0) * 1000), w[kCGWindowNumber as String]!)
            exit(0)
        }
    }
    usleep(5000)
}
print("-1 0")
SWIFT
  swiftc -O -o "$WORK/winwait" "$WORK/winwait.swift" 2>/dev/null
fi
RUNS=${RUNS:-3}
# ACCESSIBILITY=off times the window with no accessibility client (#10079): the walk socket
# turns it on otherwise, as VoiceOver would. Chat opens need it on, so none are timed then.
AX_ARGS=()
if [ "${ACCESSIBILITY:-on}" = off ]; then AX_ARGS=(--walk-no-accessibility); set --; fi

# Budgets in ms, for a Debug build on this Mac, from scripts/perf-budgets.json (#4784).
budget() { python3 -c 'import json,sys; print(json.load(open(sys.argv[1]))["night"]["mac"][sys.argv[2]])' "$REPO/scripts/perf-budgets.json" "$1"; }
B_WINDOW=$(budget "cold start: first frame"); B_LIST=$(budget "cold start: first list")
B_CHAT=$(budget "chat open")

pid_of() { pgrep -f "(Dragon Rider|Agent Loops|Agents)\.app/Contents/MacOS/Agents( Host)? --walk run-$SLUG( |$)" | head -1 || true; }
# perf_lines PID --last 1m | --start "<date>"
perf_lines() { local pid=$1; shift; /usr/bin/log show "$@" --style compact \
  --predicate "processID == $pid AND category == \"perf\"" 2>/dev/null | grep -o 'perf .*' || true; }
median() { sort -n | awk '{a[NR]=$1} END {if (NR==0) print "-"; else print a[int((NR+1)/2)]}'; }

windows=(); lists=()
for _ in $(seq 1 "$RUNS"); do
  old=$(pid_of); [ -n "$old" ] && kill "$old" && while ps -p "$old" >/dev/null; do sleep 0.05; done
  t0=$(python3 -c 'import time; print(time.time())')
  env -i HOME="$HOME" USER="$USER" LOGNAME="$USER" TMPDIR="${TMPDIR:-/tmp}" LANG=en_US.UTF-8 PATH=/usr/bin:/bin \
    open -n -g "$APP" --args --walk "run-$SLUG" -ApplePersistenceIgnoreState YES ${AX_ARGS[@]+"${AX_ARGS[@]}"}
  pid=""; for _ in $(seq 1 400); do pid=$(pid_of); [ -n "$pid" ] && break; sleep 0.01; done
  # The first on-screen window of that pid, timed from the open.
  ms=$("$WORK/winwait" "$pid" "$t0" | cut -d" " -f1) || ms=-1
  windows+=("$ms")
  first=""
  for _ in $(seq 1 100); do
    first=$(perf_lines "$pid" --last 1m | awk '/first-list/ {print $3; exit}'); [ -n "$first" ] && break; sleep 0.2
  done
  lists+=("${first:--1}")
done
pid=$(pid_of)

open_project() {
  local project=$1 window=$2
  walk tree 0 --window "$window" >/dev/null 2>&1 && return
  walk menu File "Open Project…" &&
    walk wait "$project, project," 15 --window "Open Project" &&
    walk press "$project, project," --window "Open Project"
}

chats=""; why=""
if [ "$#" -gt 0 ] && ! walk ping >/dev/null 2>&1; then
  why="the walk socket did not answer for the requested projects (requires Debug with --walk)"
elif [ "$#" -gt 0 ]; then
  walk press "=Not now" >/dev/null 2>&1 || true
  projects=(); sessions=()
  while [ "$#" -gt 0 ]; do
    project=$1; chat=$2
    shift 2
    # AppCheckout prefixes the title in this build. Use the separator to avoid
    # matching the worktree name.
    window=" · $project"
    # A session row reads "<title>, <state>" (Seeded live agent 20, Finished; #9819), so
    # match the title and its comma: not the whole label, and not "…agent 2" in "…agent 20".
    row="$chat,"
    if ! detail=$(open_project "$project" "$window" 2>&1); then
      why="could not open project '$project' for session '$chat' (${detail##*$'\n'})"
      echo "chat open: $why"
    elif ! detail=$(walk wait "$row" 15 --window "$window" 2>&1); then
      why="could not find session '$chat' in project '$project' ($detail)"
      echo "chat open: $why"
    else
      projects+=("$project")
      sessions+=("$chat")
    fi
  done
  start=$(date '+%Y-%m-%d %H:%M:%S')
  attempted=""
  for _ in $(seq 1 3); do
    for ((i=0; i<${#sessions[@]}; i++)); do
      project=${projects[i]}; chat=${sessions[i]}
      window=" · $project"; row="$chat,"
      # Each project keeps its selection. Show the draft before each sample so
      # selecting the same session again opens its transcript.
      if ! detail=$(walk press "New session |" --window "$window" 2>&1); then
        why="could not clear the selection in project '$project' before opening '$chat' ($detail)"
        echo "chat open: $why"
      elif detail=$(walk select "$row" --window "$window" 2>&1); then
        attempted="'$chat' in project '$project'"
        sleep 2.5
      else
        why="could not select session '$chat' in project '$project' ($detail)"
        echo "chat open: $why"
      fi
    done
  done
  chats=$(perf_lines "$pid" --start "$start" | awk '/chat-open [0-9]/ {print $3}')
  if [ -z "$why" ] && [ -n "$attempted" ]; then why="no timing after selecting $attempted"; fi
fi

over=0
row() { # name, values, budget
  local m; m=$(printf '%s\n' $2 | grep -v '^-1$' | median)
  local flag="ok  "; if [ "$m" = "-" ] || [ "$m" -gt "$3" ]; then flag="OVER"; over=1; fi
  printf '%s %-34s median %6s ms  (all: %s; budget %s)\n' "$flag" "$1" "$m" "$(echo $2 | tr '\n' ' ')" "$3"
}
row "cold start: first frame" "${windows[*]}" $B_WINDOW
row "cold start: first list" "${lists[*]}" $B_LIST
# A row the walk did not reach is said, not left out (#4784).
if [ -n "$chats" ]; then row "chat open" "$chats" $B_CHAT
elif [ -n "$why" ]; then echo "SKIP chat open: not measured ($why)"; fi
exit $over
