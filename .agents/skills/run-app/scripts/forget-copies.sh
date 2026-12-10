#!/bin/bash
# Remove the app's build outputs and scratch copies from Launch Services (#9064): every
# copy under /tmp or in a build folder (build/, DerivedData/). An installed copy
# (~/Applications, /Applications) is never touched.
#
#   forget-copies.sh [--dry-run]
#
# A build in a worktree (build/DD/…/Dragon Rider.app) and a scratch copy in a root
# (/tmp/run-xxxx/app/Dragon Rider.app) have the bundle id of the person's own window.
# Xcode and `open` register them with Launch Services. Anything that then opens the app by
# bundle id (a restart after an outage, a login, a link) can get one of them in place of
# ~/Applications/Dragon Rider.app: on 2026-12-09 a scratch copy came back as the live
# window and ran an unmerged branch for five hours.
#
# Removing a copy from Launch Services does not stop it and does not delete it: a copy
# that is running stays running, and `open <path>` registers it again. launch.sh runs this
# after it opens its window, stop.sh before it deletes the root. ship.sh does the same at
# install time (only_installed_host).
set -euo pipefail

DRY=0
[ "${1:-}" = "--dry-run" ] && DRY=1
LSREGISTER="${LSREGISTER:-/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister}"
# The window's bundle id, and the ids it had before the one app (#4225, #5297).
IDS="${AGENTS_APP_IDS:-com.alexecollins.agents.host com.alexecollins.agents.store com.alexecollins.agents}"

"$LSREGISTER" -dump Bundle 2>/dev/null | awk -v ids="$IDS" '
  BEGIN { n = split(ids, a, " "); for (i = 1; i <= n; i++) want[a[i]] = 1 }
  /^-----/ { path = "" }
  /^path:/ { sub(/^path: */, ""); sub(/ \(0x[0-9a-f]+\)$/, ""); path = $0 }
  /^identifier:/ && ($2 in want) && path != "" { print path }' | sort -u |
while IFS= read -r copy; do
  case "$copy" in
    /tmp/*|/private/tmp/*|/private/var/folders/*|*/build/*|*/DerivedData/*) ;;
    *) continue ;;
  esac
  # A copy that is gone cannot be opened, and lsregister cannot remove it.
  [ -d "$copy" ] || continue
  if [ "$DRY" = 1 ]; then echo "would forget $copy"; continue; fi
  if "$LSREGISTER" -u "$copy" 2>/dev/null; then echo "forgot $copy"
  else echo "could not forget $copy" >&2; fi
done
