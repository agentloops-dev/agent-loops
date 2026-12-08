#!/usr/bin/env bash
# The history a CI job needs, after actions/checkout of one commit (fetch-depth 1, #6965):
# the whole history of HEAD and of main (refs/remotes/origin/main), so `nx affected` finds
# the merge base and `git diff` reads every change since it; with --tags, the tags too
# (`git describe` in scripts/version.sh and scripts/skew-test.sh). It fetches no other
# branch: with fetch-depth 0 each job fetched every branch, the screenshots branch's
# 524 MB with them.
#
# A dropped fetch is not the job's work (#8189): GitHub can cut the HTTP/2 stream in the
# middle of the pack (curl 92, "early EOF"). The fetch is tried CI_HISTORY_TRIES times (3),
# the later tries over HTTP/1.1. When every try fails, the step warns and passes: with no
# history the base commit is not here, and each step that reads it (`git cat-file -e
# "$BASE^{commit}"`) then runs every task, not only the affected ones. A step that needs
# the tags (the mixed-versions test) fails on its own, saying it has no tag.
#
#   scripts/ci-history.sh           HEAD and main
#   scripts/ci-history.sh --tags    and the tags
set -euo pipefail

tries=${CI_HISTORY_TRIES:-3}
wait_seconds=${CI_HISTORY_WAIT:-10}

refspecs=("$(git rev-parse HEAD)" "+refs/heads/main:refs/remotes/origin/main")
if [[ ${1:-} == --tags ]]; then
	refspecs+=("+refs/tags/*:refs/tags/*")
fi

fetch() {
	# A shallow clone becomes a whole one; a whole one (a rerun on the same runner) only
	# fetches. A failed try leaves the clone as it was, so each try asks again.
	local deepen=
	if [[ $(git rev-parse --is-shallow-repository) == true ]]; then
		deepen=--unshallow
	fi
	git "$@" fetch --no-tags --quiet ${deepen:+"$deepen"} origin "${refspecs[@]}"
}

for ((try = 1; ; try++)); do
	if ((try == 1)); then
		fetch && break
	else
		fetch -c http.version=HTTP/1.1 && break
	fi
	if ((try >= tries)); then
		echo "::warning::ci-history: the history could not be read after $tries tries. Steps with no base commit run every task; a step that needs the tags fails on its own."
		echo "ci-history: $(git rev-list --count HEAD) commits from HEAD, no origin/main"
		exit 0
	fi
	echo "ci-history: try $try of $tries failed; trying again over HTTP/1.1 in ${wait_seconds}s" >&2
	sleep "$wait_seconds"
done
echo "ci-history: $(git rev-list --count HEAD) commits from HEAD, origin/main at $(git rev-parse --short origin/main), $(git tag | wc -l | tr -d ' ') tags"
