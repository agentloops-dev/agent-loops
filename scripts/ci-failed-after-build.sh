#!/bin/bash
# Did every failed Nx task finish its Swift build before it failed? (#8357)
#
#   ci-failed-after-build.sh <log>
#
# <log> is what one `nx affected` or `nx run-many` run wrote (--output-style=stream). Exits 0
# when the log names failed tasks and each failed task printed SwiftPM's "Build complete!":
# the build was good and its tests failed. Exits 1 in all other cases: a task that failed
# before its build completed (a compile or link error), a log with no failed tasks, or no log.
#
# ci-clean-retry.sh uses it to skip the second run from clean after a test failure. That run
# deletes .build, so it builds all of AgentsKit again (6 minutes or more, cold), and its tests
# then fail again, or the step runs out of time before they run (#8357). A clean build cannot
# repair a test that fails after a good build. It can repair only a restored graph that does
# not build or link.
set -uo pipefail

log=${1:?usage: ci-failed-after-build.sh <log>}
[[ -f $log ]] || exit 1

# Nx starts each task with "> nx run <project>:<target>". A task that Nx replays from its
# cache has the same header, with a mark before it and a note after it. Nx's summary lists
# the failed tasks under "Failed tasks:" as "- <project>:<target>".
sed -E $'s/\x1b\\[[0-9;]*[A-Za-z]//g' "$log" | awk '
	/^Failed tasks:/ { summary = 1; next }
	summary && /^- [^ ]+:[^ ]+$/ { failed[++n] = substr($0, 3); next }
	summary { next }
	match($0, /> nx run [^ ]+/) { task = substr($0, RSTART + 9, RLENGTH - 9); next }
	task != "" && /Build complete!/ { built[task] = 1 }
	END {
		if (n == 0) exit 1
		for (i = 1; i <= n; i++) {
			if (!(failed[i] in built)) {
				print failed[i] " failed before its build completed"
				exit 1
			}
		}
		exit 0
	}
'
