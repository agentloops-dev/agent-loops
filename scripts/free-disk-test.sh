#!/bin/bash
# Tests scripts/free-disk.sh worktrees, buildoutput and spotlight (#9185), and coredevice (#7450), on a scratch
# repo in a temporary folder, never the real disk: a copy of the script runs from the
# scratch repo's scripts/, so its main checkout is the scratch one, and HOME and
# AGENTS_RUNTIMES_HOME point into the temporary folder.
#
#   scripts/free-disk-test.sh
#
# Run by scripts/lint.sh's checks. free-disk.sh is for macOS (BSD stat, lsof), so on
# another system this says so and passes.
set -euo pipefail

[ "$(uname -s)" = Darwin ] || { echo "free-disk-test.sh: macOS only, skipped"; exit 0; }

here=$(cd "$(dirname "$0")" && pwd)
tmp=$(mktemp -d)
tmp=$(cd "$tmp" && pwd -P)
trap 'rm -rf "$tmp"' EXIT
failed=0

export HOME=$tmp/home GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@example.com GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@example.com
export AGENTS_RUNTIMES_HOME="$tmp/home/Library/Application Support/Agents/runtimes"
export AGENTS_BUILD_CACHE=$tmp/home/cache AGENTS_NIGHTLY_HOME=$tmp/nightly
mkdir -p "$HOME" "$AGENTS_BUILD_CACHE"

# A time N hours ago, for touch -t (BSD date, then GNU date).
ago() {
	local t=$(($(date +%s) - $1 * 3600))
	date -r "$t" +%Y%m%d%H%M.%S 2>/dev/null || date -d "@$t" +%Y%m%d%H%M.%S
}

check() {
	if grep -qF -- "$2" <<<"$3"; then
		echo "ok: $1"
	else
		echo "FAIL: $1: no line \"$2\" in:" >&2
		echo "$3" >&2
		failed=1
	fi
}

main=$tmp/repo
mkdir -p "$main/scripts"
cp "$here/free-disk.sh" "$main/scripts/"
printf 'build/\n.agents/worktrees/\n' >"$main/.gitignore"
git -C "$main" init -q -b main
git -C "$main" add .
git -C "$main" commit -qm init
mkdir -p "$main/.agents/worktrees"

# A runtime worktree (OpenCode's layout), with build output, nothing changed for 10 hours.
rt="$AGENTS_RUNTIMES_HOME/opencode/data/opencode/worktree/abc123"
mkdir -p "$rt"
git -C "$main" worktree add -q -b lane-old "$rt/old" 2>/dev/null
mkdir -p "$rt/old/build/DD"
echo x >"$rt/old/build/DD/blob"
# A second one, changed now.
git -C "$main" worktree add -q -b lane-new "$rt/new" 2>/dev/null
mkdir -p "$rt/new/build"
echo x >"$rt/new/build/blob"
# A locked one, old.
git -C "$main" worktree add -q -b lane-locked "$rt/locked" 2>/dev/null
git -C "$main" worktree lock "$rt/locked"
# A folder that is no repo at all.
mkdir -p "$rt/plain"
echo x >"$rt/plain/file"
find "$rt/old" "$rt/locked" "$rt/plain" -exec touch -h -t "$(ago 10)" {} +

out=$(bash "$main/scripts/free-disk.sh" spotlight --dry-run)
check "spotlight dry run" "would make $main/.agents/worktrees/.metadata_never_index" "$out"
[ ! -e "$main/.agents/worktrees/.metadata_never_index" ] || { echo "FAIL: dry run made a file" >&2; failed=1; }

out=$(bash "$main/scripts/free-disk.sh" buildoutput --dry-run)
check "buildoutput sees a runtime worktree" "would free 0.0 GB: old/build" "$out"
check "buildoutput keeps one changed now" "kept new: a file changed in the last 1h" "$out"
check "buildoutput keeps a locked one" "kept locked: locked" "$out"
check "buildoutput keeps a folder in no repo" "kept plain: not a linked worktree of a repo" "$out"
[ -e "$rt/old/build/DD/blob" ] || { echo "FAIL: dry run removed build output" >&2; failed=1; }

out=$(bash "$main/scripts/free-disk.sh" buildoutput)
check "buildoutput frees it" "freed 0.0 GB: old/build" "$out"
check "buildoutput makes the Spotlight files" "made $AGENTS_BUILD_CACHE/.metadata_never_index" "$out"
[ ! -e "$rt/old/build" ] || { echo "FAIL: build output of old is still there" >&2; failed=1; }
[ -e "$rt/new/build/blob" ] || { echo "FAIL: build output of new is gone" >&2; failed=1; }
[ -e "$main/.agents/worktrees/.metadata_never_index" ] || { echo "FAIL: no .metadata_never_index in worktrees" >&2; failed=1; }

out=$(bash "$main/scripts/free-disk.sh" worktrees --dry-run)
check "worktrees would remove an old runtime worktree" "would remove old" "$out"
check "worktrees keeps a new one" "kept new: changed 0h ago" "$out"
[ -d "$rt/old" ] || { echo "FAIL: dry run removed a worktree" >&2; failed=1; }

# A process that works in the old one keeps it.
(cd "$rt/old" && exec sleep 30) &
sleeper=$!
sleep 1
out=$(bash "$main/scripts/free-disk.sh" worktrees --dry-run)
kill "$sleeper" 2>/dev/null || true
wait "$sleeper" 2>/dev/null || true
check "worktrees keeps one a process works in" "kept old: a process works in it" "$out"

out=$(bash "$main/scripts/free-disk.sh" worktrees)
check "worktrees removes the old one" "removing old" "$out"
[ ! -e "$rt/old" ] || { echo "FAIL: old is still there" >&2; failed=1; }
git -C "$main" rev-parse -q --verify lane-old >/dev/null || { echo "FAIL: branch lane-old is gone" >&2; failed=1; }
[ -d "$rt/locked" ] && [ -d "$rt/plain" ] && [ -d "$rt/new" ] || { echo "FAIL: a kept folder is gone" >&2; failed=1; }

# coredevice: a container the shell cannot read (#7450) is kept, and the step exits 0.
cd_deltas="$HOME/Library/Containers/com.apple.CoreDevice.CoreDeviceService/Data/Library/Caches/AppInstallationBinaryDeltas"
mkdir -p "$cd_deltas/app"
chmod 000 "$cd_deltas"
if out=$(bash "$main/scripts/free-disk.sh" coredevice 2>&1); then
	check "coredevice keeps a container it cannot read" "kept CoreDevice install deltas: no access to the container" "$out"
else
	echo "FAIL: coredevice exited non-zero on a container it cannot read: $out" >&2
	failed=1
fi
chmod 755 "$cd_deltas"
if ! pgrep -q devicectl; then
	out=$(bash "$main/scripts/free-disk.sh" coredevice)
	check "coredevice removes deltas it can read" "removed CoreDevice install deltas" "$out"
	[ ! -e "$cd_deltas/app" ] || { echo "FAIL: the CoreDevice delta is still there" >&2; failed=1; }
fi

exit "$failed"
