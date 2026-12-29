#!/usr/bin/env bash
# go:test (#5719): `go test <flags> ./...` over the module, with each slow package's tests split
# into shards that run beside the rest, each its own `go test -run '^(A|B|…)$'` process.
#
# `go test` runs packages side by side but a package's tests one after another (only one of
# internal/agentsd's 1,300 tests calls t.Parallel). On CI's macOS runner internal/agentsd alone
# took 7.3 of the step's 9.8 minutes, the other packages were done in about 2, and the cores
# stood idle for the rest. Every test still runs once: the shards are the package's own
# `go test -list` at this commit, dealt out in turn, and a name that no shard ran is an error.
#
# Go's -timeout (10m) holds for each shard's process. All shards share the machine's cores, so a
# shard's time follows its share of the work, not its package's size: internal/agentsd in three
# shards on CI's 3-core Mac took up to 601 s and timed out (#8801). So agentsd has more, smaller
# shards, and at most GO_TEST_JOBS `go test` processes run at once; the others wait in line and
# their clock starts when they do. A real hang still fails its shard after 10m.
#
#   Go/scripts/go-test.sh -race            # what go:test runs (Go/project.json)
#   GO_TEST_SHARDS=1 Go/scripts/go-test.sh # no split
#   GO_TEST_JOBS=3 Go/scripts/go-test.sh   # at most 3 go test processes at once (default 6)
#   GO_TEST_LOG_DIR=dir Go/scripts/go-test.sh -race  # keep each shard's log and summary.txt in dir
#
# After each shard's log, and again at the end, it prints a summary of each shard: its exit code
# and its result lines (`--- FAIL`, `FAIL`, `ok`, `panic:`, `fatal error:`, `test timed out`,
# `DATA RACE`, `race: limit`, `signal:`), and the last lines of a shard that has no result line
# or that a signal stopped (#6008). Nx can stop reading a task's output before its end, so CI
# also prints summary.txt and uploads the logs in a step of its own.
#
# Through Go/scripts/go.sh, so a Mac gets its clean environment and caches. Lease "build" first.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
go_sh="$here/go.sh"
# Go ignores file reads outside its module when validating cached test results (#8001).
# Go always includes GODEBUG in the test result key, and the runtime ignores this custom
# setting, so its value can track those files without changing the binaries. Each package
# gets only the hash of the outside files that it reads (metadata.goTestReaders in
# Go/project.json, #10703), so each key group is its own `go test` process; a package that
# reads none has no hash and stays cached when an outside file changes. The check fails first
# when a Go file names an outside path that its package's globs do not cover.
python3 "$here/go-test-inputs.py" check
# "<import path> <hash>" for each package that reads outside files.
input_keys=$(python3 "$here/go-test-inputs.py" keys)
base_godebug=${GODEBUG:-}
key_of() { awk -v p="$1" '$1 == p { print $2 }' <<<"$input_keys"; }
# The GODEBUG for a key: the caller's own, with the hash after it.
godebug_for() {
	if [[ -z $1 ]]; then
		echo "$base_godebug"
	else
		echo "${base_godebug:+$base_godebug,}agentsgotestinputs=$1"
	fi
}
# GO_TEST_SHARDS, when set, is every slow package's shard count.
shards=${GO_TEST_SHARDS:-}
jobs=${GO_TEST_JOBS:-6}
# The packages to split, slowest first, each with its shard count (add one when it sets the
# step's time). Keep each shard of a package well under 10m on CI's Mac (#8801).
slow_pkgs=(./internal/agentsd:8 ./internal/controlplane:3)
args=("$@")

if [[ -n ${GO_TEST_LOG_DIR:-} ]]; then
	out=$GO_TEST_LOG_DIR
	mkdir -p "$out"
	rm -f "$out"/*.log "$out/summary.txt"
else
	out=$(mktemp -d "${TMPDIR:-/tmp}/go-test.XXXXXX")
	trap 'rm -rf "$out"' EXIT
fi

slow_paths=$("$go_sh" list "${slow_pkgs[@]%:*}")
# The other packages by key: rest_keys[i] is a key ("" for none), rest_groups[i] its packages.
rest_keys=() rest_groups=()
while IFS= read -r pkg; do
	grep -qxF "$pkg" <<<"$slow_paths" && continue
	key=$(key_of "$pkg")
	found=
	for i in "${!rest_keys[@]}"; do
		if [[ ${rest_keys[$i]} == "$key" ]]; then
			rest_groups[i]="${rest_groups[$i]} $pkg"
			found=1
			break
		fi
	done
	if [[ -z $found ]]; then
		rest_keys+=("$key")
		rest_groups+=("$pkg")
	fi
done < <("$go_sh" list ./...)

# With a log folder (CI), the machine's load, memory and swap every 30 s in load.log, so a slow
# run shows whether it waited on the cores, on memory or on neither (#7480).
sampler=
if [[ -n ${GO_TEST_LOG_DIR:-} ]]; then
	sample() {
		if [[ $(uname) == Darwin ]]; then
			echo "cores $(sysctl -n hw.ncpu), memory $(($(sysctl -n hw.memsize) / 1048576)) MB"
		else
			echo "cores $(nproc), $(grep MemTotal /proc/meminfo)"
		fi
		while :; do
			echo "== $(date -u +%H:%M:%S) load $(uptime | sed 's/.*load averages*: //')"
			if [[ $(uname) == Darwin ]]; then
				sysctl -n vm.swapusage
				vm_stat | grep -E '^(Pages (free|active|wired down|occupied by compressor)|Pageouts|Swapouts)' || true
			else
				grep -E '^(MemAvailable|SwapTotal|SwapFree):' /proc/meminfo || true
			fi
			# The largest processes: which test binaries and compilers hold the memory and cores.
			ps -Ao rss=,pcpu=,comm= | sort -nr | head -n 8 | awk '{ printf "  %6d MB %5s%% %s\n", $1 / 1024, $2, $NF }' || true
			sleep 30
		done
	}
	sample >"$out/load.log" 2>&1 &
	sampler=$!
	trap 'kill "$sampler" 2>/dev/null || true' EXIT
fi

pids=() logs=() shard_names=() codes=()
# Shards that wait for a place: their names, packages, -run patterns and GODEBUG.
queued_names=() queued_pkgs=() queued_parts=() queued_godebug=()
start() { # name, GODEBUG, then the go test arguments
	local name=$1 log="$out/$1.log" godebug=$2
	shard_names+=("$1")
	shift 2
	echo "go-test.sh: shard $name starts at $(date -u +%H:%M:%S)" >&2
	GODEBUG=$godebug "$go_sh" test "$@" >"$log" 2>&1 &
	pids+=("$!")
	logs+=("$log")
}

# How many shards still run. bash reaps a child as it ends, so `kill -0` fails for it.
running() {
	local n=0 pid
	for pid in "${pids[@]}"; do
		kill -0 "$pid" 2>/dev/null && n=$((n + 1))
	done
	echo "$n"
}

# Start queued shards, in order, while fewer than $jobs run.
start_queued() {
	while ((${#queued_names[@]} > 0)) && (($(running) < jobs)); do
		start "${queued_names[0]}" "${queued_godebug[0]}" ${args[@]+"${args[@]}"} -run "^(${queued_parts[0]})\$" "${queued_pkgs[0]}"
		queued_names=("${queued_names[@]:1}")
		queued_pkgs=("${queued_pkgs[@]:1}")
		queued_parts=("${queued_parts[@]:1}")
		queued_godebug=("${queued_godebug[@]:1}")
	done
}

# The lines that say how a shard ended. `go test` prints them at the start of a line, except
# the race detector's and a timeout's, which can follow other output.
result_lines='^(--- FAIL|FAIL|ok |panic:|fatal error:|signal: )|test timed out|WARNING: DATA RACE|race: limit'

# One shard's summary: its exit code, its result lines, and when it has no `ok` or `FAIL`
# result line, or a signal stopped it (exit code over 128), its last 40 lines.
shard_summary() { # index
	local i=$1 log=${logs[$1]} code=${codes[$1]}
	echo "go-test.sh: shard ${shard_names[$i]} exit code $code"
	grep -E "$result_lines" "$log" | sed 's/^/  /' || true
	if ((code > 128)) || { ((code != 0)) && ! grep -qE '^(FAIL|ok )' "$log"; }; then
		echo "  the shard has no result line; its last 40 lines:"
		tail -n 40 "$log" | sed 's/^/  | /'
	fi
}

# The rest first, so its build and tests run while the slow packages' test binaries build for
# `-list` (on CI's macOS runner that build took 1.5 to 4 minutes before a shard could start).
# "rest" reads no outside file; rest-inputs-<n> is one key group of readers.
g=0
for i in "${!rest_keys[@]}"; do
	read -r -a group <<<"${rest_groups[$i]}"
	if [[ -z ${rest_keys[$i]} ]]; then
		name=rest
	else
		g=$((g + 1))
		name=rest-inputs-$g
	fi
	start "$name" "$(godebug_for "${rest_keys[$i]}")" "$@" "${group[@]}"
done

n=0
for entry in "${slow_pkgs[@]}"; do
	pkg=${entry%:*}
	k=${shards:-${entry##*:}}
	pkg_godebug=$(godebug_for "$(key_of "$("$go_sh" list "$pkg")")")
	# The test binary is built here, with the same flags, so the shards find it in the cache.
	if ! list=$(GODEBUG=$pkg_godebug "$go_sh" test "$@" -list '.*' "$pkg"); then
		wait "${pids[@]}" || true
		cat "${logs[@]}"
		exit 1
	fi
	names=$(grep -E '^(Test|Example|Fuzz)' <<<"$list" || true)
	if [[ -z $names ]]; then
		echo "go-test.sh: $pkg lists no tests" >&2
		wait "${pids[@]}" || true
		exit 1
	fi
	listed=$(wc -l <<<"$names" | tr -d ' ')
	dealt=0
	for ((s = 0; s < k; s++)); do
		part=$(awk -v s="$s" -v k="$k" 'NR % k == s' <<<"$names" | paste -sd '|' -)
		[[ -z $part ]] && continue
		dealt=$((dealt + $(tr '|' '\n' <<<"$part" | wc -l)))
		n=$((n + 1))
		queued_names+=("$(basename "$pkg")-$n")
		queued_pkgs+=("$pkg")
		queued_parts+=("$part")
		queued_godebug+=("$pkg_godebug")
	done
	start_queued
	if ((dealt != listed)); then
		echo "go-test.sh: $pkg listed $listed tests but dealt $dealt" >&2
		wait "${pids[@]}" || true
		exit 1
	fi
done

while ((${#queued_names[@]} > 0)); do
	sleep 2
	start_queued
done

failed=0
for i in "${!pids[@]}"; do
	code=0
	wait "${pids[$i]}" || code=$?
	codes[i]=$code
	((code == 0)) || failed=1
	cat "${logs[$i]}"
	shard_summary "$i"
done

if [[ -n $sampler ]]; then
	kill "$sampler" 2>/dev/null || true
	wait "$sampler" 2>/dev/null || true
fi

# Again, all together at the end, and in summary.txt for CI's own step.
{
	echo "go-test.sh: summary of ${#pids[@]} shards"
	for i in "${!pids[@]}"; do
		shard_summary "$i"
	done
} | tee "$out/summary.txt"
exit "$failed"
