#!/bin/bash
# Launch the scratch Remote with --fake -- -fakeWorkflows MODE.
set -euo pipefail

walk="$(dirname "$0")/../../.agents/skills/run-app/scripts/walk.py"
remote() { "$walk" remote "$@"; }

layout="${1:?Use phone or pad}"
mode="${2:-ready}"

remote wait '=Projects' 45
remote press 'Agents'
if [ "$layout" = phone ]; then
    remote wait '=More'
    remote press '=More'
    remote wait '=Workflows'
    remote press '=Workflows'
else
    remote wait 'Workflows'
    remote press 'Workflows'
fi

case "$mode" in
    failed)
        remote wait 'Could not read workflows'
        remote press '=Try Again'
        remote wait 'Could not read workflows'
        ;;
    empty)
        remote wait '=No workflows'
        ;;
    ready|runs-failed)
        remote wait 'Nightly dependency check'
        remote press 'Nightly dependency check'
        remote wait '=Run now'
        if [ "$mode" = runs-failed ]; then
            remote wait 'Could not read runs'
        else
            remote scroll 'No runs yet'
            remote wait '=No runs yet'
        fi
        ;;
esac
