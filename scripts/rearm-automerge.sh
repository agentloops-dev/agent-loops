#!/usr/bin/env bash
# Turn a pull request's auto-merge off and on again (#1741).
#
#   scripts/rearm-automerge.sh PR...                re-arm these PRs now
#   scripts/rearm-automerge.sh --stalled [MINUTES]  re-arm, once per head, every open PR that is
#                                                   CLEAN with auto-merge on and has been for
#                                                   MINUTES (default 10); says so in a PR comment.
#                                                   It also reruns, once per head, a cancelled ci
#                                                   run (below)
#
# GitHub can leave auto-merge armed on a PR that is CLEAN and green and never merge it. On
# 2026-10-20 it did so three times (#1638, #1642, #1735): auto-merge was turned on while the
# PR's base had just moved (a stack landing bottom-up, so GitHub retargeted the next PR to
# main), and the last required check going green did not merge it. Turning auto-merge off
# and on again merged each one within four seconds.
#
# So a lane runs `scripts/rearm-automerge.sh <pr>` after it changes a PR's base, or after it
# turns auto-merge on for a PR whose base just moved. A landing lane runs `--stalled` to catch
# the ones nobody re-armed. `--stalled` re-arms a PR only once per head commit; a PR it has
# re-armed before at the same head is listed for a person to look at.
#
# A required check whose job reached its timeout-minutes, or lost its runner, ends Cancelled,
# not Failed: no checks.failed, no red mark, and auto-merge waits with no message (#879, #895).
# ci.yml gives its long steps a timeout under the job's (#5609), so a slow step fails instead.
# For what is left, `--stalled` also reruns the failed and cancelled jobs of a PR's newest ci
# run when that run is cancelled, no newer ci run replaced it, and it ran on the PR's head. It
# does this once per head, and says so in a PR comment; a second cancel at the same head is
# listed for a person to look at. This replaces the ci-cancelled workflow (#897, #5609).
#
# GH_REPO picks the repository, as for gh; by default it is this checkout's.
set -euo pipefail

me=$(basename "$0")
die() { echo "$me: $*" >&2; exit 1; }

# The repository only allows squash merges. The squash message that auto-merge was turned on
# with, such as the commit trailers of scripts/automerge.sh (#6362), is kept: read first, then
# given again. With none read, GitHub's own message.
rearm() {
	local pr=$1 body file
	body=$(gh pr view "$pr" --json autoMergeRequest --jq '.autoMergeRequest.commitBody // ""' 2>/dev/null) || body=""
	gh pr merge "$pr" --disable-auto >/dev/null 2>&1 || true
	if [[ -n $body ]]; then
		file=$(mktemp "${TMPDIR:-/tmp}/rearm-$pr.XXXXXX")
		printf '%s\n' "$body" >"$file"
		gh pr merge "$pr" --auto --squash --body-file "$file" >/dev/null || { rm -f "$file"; die "could not turn auto-merge on again for #$pr"; }
		rm -f "$file"
	else
		gh pr merge "$pr" --auto --squash >/dev/null || die "could not turn auto-merge on again for #$pr"
	fi
	echo "$me: re-armed auto-merge on #$pr"
}

# One line per open PR with auto-merge on: number, merge state, head sha, the minutes since
# the latest of: auto-merge turned on, any check on the head finishing; and the head branch.
open_auto_prs() {
	gh pr list --state open --limit 200 \
		--json number,mergeStateStatus,headRefOid,autoMergeRequest,statusCheckRollup \
		--jq '.[] | select(.autoMergeRequest != null)
			| ([.autoMergeRequest.enabledAt]
				+ [.statusCheckRollup[]? | (.completedAt // .createdAt // empty)
					| select(startswith("0001-") | not)]
				| map(sub("\\.[0-9]+Z$"; "Z") | fromdateiso8601) | max) as $since
			| [.number, .mergeStateStatus, .headRefOid, (((now - $since) / 60) | floor), .headRefName]
			| @tsv'
}

# True when a comment on the PR has this marker: how this script does a thing once per head.
has_marker() {
	gh pr view "$1" --json comments --jq '.comments[].body' | grep -qF -- "$2"
}

# A new push starts a newer run, so only look at the latest run on this branch.
latest_cancelled_run() {
	gh run list --workflow ci --branch "$1" --event pull_request --limit 1 \
		--json databaseId,headSha,status,conclusion \
		--jq '.[] | select(.status == "completed" and .conclusion == "cancelled")
			| [.databaseId, .headSha] | @tsv'
}

rerun_cancelled() {
	local pr=$1 head=$2 run=$3 marker
	[[ -n $run && ${run#*$'\t'} == "$head" ]] || return 0
	run=${run%%$'\t'*}
	marker="<!-- rerun-cancelled-ci $head -->"
	if has_marker "$pr" "$marker"; then
		echo "$me: #$pr: ci run $run is cancelled again after a rerun at this head: a person should look"
		return 0
	fi
	if ! gh run rerun "$run" --failed >/dev/null; then
		echo "$me: #$pr: could not rerun ci run $run" >&2
		return 0
	fi
	echo "$me: #$pr: started the cancelled jobs of ci run $run again"
	gh pr comment "$pr" --body "The cancelled jobs of ci run $run were started again by \`scripts/rearm-automerge.sh --stalled\`. A cancelled required check does not fail, so auto-merge waits with no message (#5609). If it is cancelled again at this head, a person must look at it.

$marker" >/dev/null
}

repair_batch() {
	local results=$1 row pr state head age branch marker i=0
	local -a pids
	shift
	# The lookups are independent. Keep the writes in PR list order.
	for row in "$@"; do
		IFS=$'\t' read -r pr state head age branch <<< "$row"
		if [[ $state != CLEAN ]]; then
			latest_cancelled_run "$branch" >"$results/$i" &
			pids[i]=$!
		fi
		i=$((i + 1))
	done
	i=0
	for row in "$@"; do
		IFS=$'\t' read -r pr state head age branch <<< "$row"
		if [[ $state != CLEAN ]]; then
			if ! wait "${pids[i]}"; then
				wait
				return 1
			fi
			rerun_cancelled "$pr" "$head" "$(<"$results/$i")"
		else
			rearm_stalled "$pr" "$head" "$age"
		fi
		i=$((i + 1))
	done
}

rearm_stalled() {
	local pr=$1 head=$2 age=$3 marker
	marker="<!-- rearm-automerge $head -->"
	if has_marker "$pr" "$marker"; then
		echo "$me: #$pr is still CLEAN and unmerged ${age}m on, after a re-arm at this head: a person should look"
		return 0
	fi
	rearm "$pr" || return 0
	gh pr comment "$pr" --body "Auto-merge re-armed by \`scripts/rearm-automerge.sh --stalled\`: this PR was CLEAN with auto-merge on for ${age} minutes and had not merged (#1741).

$marker" >/dev/null
}

stalled() (
	local minutes=${1:-10}
	[[ $minutes =~ ^[0-9]+$ ]] || die "MINUTES must be a whole number, not '$minutes'"
	local found=0 row pr state head age branch results size=0
	local -a batch
	results=$(mktemp -d "${TMPDIR:-/tmp}/rearm-runs.XXXXXX")
	trap 'rm -rf -- "$results"' EXIT
	while IFS= read -r row; do
		IFS=$'\t' read -r pr state head age branch <<< "$row"
		[[ -n $pr ]] || continue
		if [[ $state == CLEAN ]]; then
			[[ $age -ge $minutes ]] || continue
			found=1
		fi
		batch[size]=$row
		size=$((size + 1))
		if [[ $size == 4 ]]; then
			repair_batch "$results" "${batch[@]}"
			batch=()
			size=0
		fi
	done < <(open_auto_prs)
	if [[ $size != 0 ]]; then
		repair_batch "$results" "${batch[@]}"
	fi
	[[ $found == 1 ]] || echo "$me: no PR is CLEAN with auto-merge on for ${minutes}m or more"
)

[[ $# -gt 0 ]] || die "usage: $me PR... | --stalled [MINUTES]"
if [[ $1 == --stalled ]]; then
	stalled "${2:-10}"
	exit 0
fi
status=0
for pr in "$@"; do
	[[ $pr =~ ^[0-9]+$ ]] || die "not a PR number: '$pr'"
	rearm "$pr" || status=1
done
exit "$status"
