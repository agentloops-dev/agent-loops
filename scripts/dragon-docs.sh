#!/bin/sh
# The dragon command reference, made from the cobra tree (#6691).
#
#   scripts/dragon-docs.sh gen   rewrite docs/reference/dragon-commands.md
#   scripts/dragon-docs.sh check fail when the committed page is stale (TestReferencePageIsFresh)
set -eu
cd "$(dirname "$0")/.."
case "${1:-}" in
gen) Go/scripts/go.sh run ./cmd/dragon gen-docs > docs/reference/dragon-commands.md ;;
check) Go/scripts/go.sh test -count=1 -run '^TestReferencePageIsFresh$' ./cmd/dragon/ ;;
*) echo "usage: scripts/dragon-docs.sh gen|check" >&2; exit 2 ;;
esac
