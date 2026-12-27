#!/bin/sh
# Make a release's Linux tarball for one architecture: agentsd, agents-control, the MCP servers
# Agent Loops ships (#700), each beside its .sha256, and VERSION. It has no web page since the
# web client went (#10653, #10670).
#
#   scripts/release-linux-tarball.sh SERVERS ARCH OUT.tar.gz
set -eu

[ $# = 3 ] || { echo "usage: release-linux-tarball.sh SERVERS ARCH OUT.tar.gz" >&2; exit 2; }
servers=$(CDPATH= cd -- "$1" && pwd)
arch=$2
out=$3

set --
for program in agentsd agents-control github-mcp linear-mcp gitlab-mcp email-mcp jira-mcp slack-mcp \
	googlechat-mcp whatsapp-mcp sentry-mcp betterstack-mcp forgejo-mcp bitbucket-mcp azuredevops-mcp \
	azureboards-mcp; do
	set -- "$@" "$program-linux-$arch" "$program-linux-$arch.sha256"
done
# No ._ files from a Mac's extended attributes.
COPYFILE_DISABLE=1 tar -czf "$out" -C "$servers" "$@" VERSION
