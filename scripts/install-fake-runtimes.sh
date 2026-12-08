#!/bin/sh
# Copy the stand-in ACP runtime into <dir> under each built-in runtime's executable name
# (npx stands in for Claude), for a scratch host started with AGENTS_TEST_RUNTIMES=<dir>:
# that host starts runtimes from <dir> only (#8289). run-app's launch.sh does both. Test-only.
set -eu
dir=${1:?usage: install-fake-runtimes.sh <dir>}
case "$dir" in
  "$HOME"/Library*|"$HOME"/.local*|"$HOME"/.grok*) echo "refusing $dir: that is where real runtimes live" >&2; exit 2 ;;
esac
here=$(cd "$(dirname "$0")" && pwd)
mkdir -p "$dir"
names="npx grok copilot cursor-agent codex-acp agy_acp_server opencode"
for name in $names; do
  cp "$here/fake-acp-runtime.py" "$dir/$name"
  chmod +x "$dir/$name"
done
echo "$dir: $names (write spent or ok to <dir>/<name>.behaviour)" >&2
