#!/bin/sh
# Make a release's Linux tarball for one architecture: agentsd, agents-control, the MCP servers
# Agent Loops ships (#700), each beside its .sha256, and VERSION. With a DIST other than -, also
# web/, a built web page that `agentsd install --control` puts in place (#7288); a release has
# none since the web client went (#10653), so release-host.sh passes -. Go/internal/controlsetup's
# test installs from what it makes.
#
#   scripts/release-linux-tarball.sh SERVERS DIST|- ARCH OUT.tar.gz
set -eu

[ $# = 4 ] || { echo "usage: release-linux-tarball.sh SERVERS DIST ARCH OUT.tar.gz" >&2; exit 2; }
servers=$(CDPATH= cd -- "$1" && pwd)
dist=$2
arch=$3
out=$4

stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
page=
if [ "$dist" != - ]; then
	grep -q ' Web/dist/index.html$' "$dist/MANIFEST" 2>/dev/null || {
		echo "No web page in $dist." >&2
		exit 1
	}
	cp -R "$dist" "$stage/web"
	page=web
fi

set --
for program in agentsd agents-control github-mcp linear-mcp gitlab-mcp email-mcp jira-mcp slack-mcp \
	googlechat-mcp whatsapp-mcp sentry-mcp betterstack-mcp forgejo-mcp bitbucket-mcp azuredevops-mcp \
	azureboards-mcp; do
	set -- "$@" "$program-linux-$arch" "$program-linux-$arch.sha256"
done
# No ._ files from a Mac's extended attributes.
if [ -n "$page" ]; then
	COPYFILE_DISABLE=1 tar -czf "$out" -C "$servers" "$@" VERSION -C "$stage" web
else
	COPYFILE_DISABLE=1 tar -czf "$out" -C "$servers" "$@" VERSION
fi
