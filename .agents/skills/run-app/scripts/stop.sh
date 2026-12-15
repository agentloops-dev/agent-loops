#!/bin/bash
# Take down one scratch set-up: its window, its host, the host's agents, its control
# plane, and its root.
#
#   stop.sh /tmp/run-xxxx [--keep]    --keep leaves the root and its side files on disk to read
#
# Without --keep it also removes the files launch.sh and the walks write next to the root
# (/tmp/run-xxxx-build.log, .env, .err, -shots/, -*.png, -chrome*…): 264 of them had
# piled up when nothing removed them (#2400). Run it again on a kept root once read.
#
# Check the live process for its exact scratch root. A PID file can be missing or stale.
set -euo pipefail

ROOT="${1:-}"
KEEP=0
[ "${2:-}" = "--keep" ] && KEEP=1
WALK="${ROOT#/tmp/}"
if [[ "$ROOT" != "/tmp/$WALK" || ! "$WALK" =~ ^run-[A-Za-z0-9_-]+$ || -L "$ROOT" ]]; then
  echo "refusing: $ROOT is not a root launch.sh made" >&2
  exit 2
fi

SCRIPTS="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)"
if [ -d "$ROOT/lifecycle" ]; then
  # A manual stop and the monitor can arrive together.
  mkdir "$ROOT/lifecycle/stopping" 2>/dev/null || exit 0
  trap 'rmdir "$ROOT/lifecycle/stopping" 2>/dev/null || true' EXIT
fi

# A scratch Agents app on this root (AGENTS_ROOT=$ROOT) leaves launchd jobs of its own,
# labelled by the root's hash, their plists in $ROOT, $ROOT/control or $ROOT/host. They are
# KeepAlive, so they go first: a helper killed before its job is booted out is started
# again at once. Only labels whose plist is in this root are touched.
for plist in "$ROOT"/com.alexecollins.agentshost.*.scratch-*.plist "$ROOT"/control/com.alexecollins.agentshost.*.scratch-*.plist "$ROOT"/host/com.alexecollins.agentshost.*.scratch-*.plist; do
  [ -e "$plist" ] || continue
  label="$(basename "$plist" .plist)"
  if launchctl print "gui/$(id -u)/$label" >/dev/null 2>&1; then
    echo "booting out $label"
    launchctl bootout "gui/$(id -u)/$label" 2>/dev/null || true
  fi
done

python3 "$SCRIPTS/stop-processes.py" "$ROOT"
[ ! -d "$ROOT/lifecycle" ] || touch "$ROOT/lifecycle/stopped"

# The window's pairing for this walk: in Application Support since the window is one app
# with the host (#4225), and in the App Store window's container before.
rm -rf "$HOME/Library/Application Support/Agents/walks/$WALK"
rm -rf "$HOME/Library/Containers/com.alexecollins.agents.store/Data/Library/Application Support/Agents/walks/$WALK"
# And its defaults, a domain of its own (#1029); a window still quitting is caught by the
# next launch's sweep, since its walk folder has gone.
for WALK_DEFAULTS in "$HOME/Library/Preferences/com.alexecollins.agents.host.walk.$WALK" \
  "$HOME/Library/Containers/com.alexecollins.agents.store/Data/Library/Preferences/com.alexecollins.agents.store.walk.$WALK"; do
  defaults delete "$WALK_DEFAULTS" >/dev/null 2>&1 || true
  rm -f "$WALK_DEFAULTS.plist"
done

# The copy of the app that --outside-checkout made in the root leaves Launch Services
# before it goes, so that nothing opens it by bundle id in place of the person's own
# window (#9064). Also with --keep: the root stays to read, not to be opened.
LSREGISTER=/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister
for copy in "$ROOT"/app/*.app; do
  [ -d "$copy" ] || continue
  "$LSREGISTER" -u "$copy" 2>/dev/null && echo "removed $copy from Launch Services" || true
done

if [ "$KEEP" = 0 ]; then
  rm -rf "$ROOT"
  echo "removed $ROOT"
  # The side files: only names that start with this root's own slug, followed by `-` or
  # `.`. A slug may hold a dash, so /tmp/run-a-* can match another set-up's root
  # /tmp/run-a-b: anything that looks like a root this skill made is left alone.
  for side in "$ROOT"-* "$ROOT".*; do
    [ -e "$side" ] || [ -L "$side" ] || continue
    if [ -d "$side" ] && { [ -d "$side/lifecycle" ] || [ -e "$side/daemon.lock" ] || [ -e "$side/daemon.sock" ] || [ -d "$side/control" ]; }; then
      echo "leaving $side: a root of its own" >&2
      continue
    fi
    rm -rf "$side"
  done
  echo "removed $ROOT-* and $ROOT.*"
else
  echo "kept $ROOT"
fi

echo "clean"
