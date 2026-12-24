#!/bin/sh
# The ready-made workflows and skills (#5091), and the examples of the machine scripts (#7461), are
# in agentloops-dev/dotagents, not in agentsd.
# Each release pins one tag of it and that tag's commit (Go/internal/agentsd/testdata/dotagents.pin),
# and keeps a copy of that tag in Go/internal/agentsd/testdata/dotagents for the tests, which
# never use the network.
#
#   scripts/dotagents.sh pin <tag>   set the pin to <tag> and its commit, and write the copy
#   scripts/dotagents.sh check       fail when the copy is not the pinned tag's files, or the
#                                    tag is not the pinned commit
#
# DOTAGENTS_URL clones another repository (a fork, or a folder in a test). After `pin`, run
# agentsd's tests (scripts/nx.sh run go:test, under the "build" lease): they check that each skill
# names only the tools this release serves.
set -eu
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
go_file="$root/Go/internal/agentsd/testdata/dotagents.pin"
copy="$root/Go/internal/agentsd/testdata/dotagents"
url=${DOTAGENTS_URL:-https://github.com/agentloops-dev/dotagents.git}

# copy <from> <to>: the files of a tag that the tests read: workflows/, skills/ and scripts/.
copy() {
	cp -R "$1/workflows" "$1/skills" "$2/"
	if [ -d "$1/scripts" ]; then cp -R "$1/scripts" "$2/"; fi
}

pinned() { sed -n "s/^$1=\(.*\)$/\1/p" "$go_file"; }

# fetch <tag> <dir>: a shallow clone of the tag into dir; it prints the commit.
fetch() {
	git -c advice.detachedHead=false clone -q --depth=1 --branch "$1" -- "$url" "$2"
	git -C "$2" rev-parse HEAD
}

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

case "${1:-}" in
pin)
	tag=${2:?usage: scripts/dotagents.sh pin <tag>}
	commit=$(fetch "$tag" "$tmp/d")
	rm -rf "$copy"
	mkdir -p "$copy"
	copy "$tmp/d" "$copy"
	printf 'tag=%s\ncommit=%s\n' "$tag" "$commit" >"$go_file"
	echo "dotagents: pinned $tag ($commit); the copy is in ${copy#"$root"/}"
	;;
check)
	tag=$(pinned tag)
	want=$(pinned commit)
	if [ -z "$want" ]; then
		echo "dotagents: no commit is pinned: run scripts/dotagents.sh pin <tag>" >&2
		exit 1
	fi
	commit=$(fetch "$tag" "$tmp/d")
	if [ "$commit" != "$want" ]; then
		echo "dotagents: $tag is $commit, not the pinned $want: the tag moved" >&2
		exit 1
	fi
	mkdir -p "$tmp/want"
	copy "$tmp/d" "$tmp/want"
	if ! diff -r "$tmp/want" "$copy"; then
		echo "dotagents: the copy is not $tag: run scripts/dotagents.sh pin $tag" >&2
		exit 1
	fi
	echo "dotagents: the copy is $tag ($commit)"
	;;
*)
	echo "usage: scripts/dotagents.sh pin <tag> | check" >&2
	exit 2
	;;
esac
