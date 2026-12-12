#!/bin/bash
# Run with the scratch Remote in -fakeWork ready, empty or failed mode.
# For stale, run ready first and relaunch in failed mode without uninstalling.
set -euo pipefail

walk="$(dirname "$0")/../../.agents/skills/run-app/scripts/walk.py"
remote() { "$walk" remote "$@"; }

work='=Work'
case "${AGENTS_WALK_SIM:-}" in
    iPad*) work='Work tab' ;;
esac
remote wait "$work" 45
remote press "$work"
remote wait '=Plan' 35
if ! remote find 'Deploys'; then remote scroll --to bottom; fi
remote wait 'Deploys' 15
remote press 'Deploys'

case "${1:-ready}" in
    ready)
        remote wait '=testing'
        if ! remote find '=Try Again'; then remote scroll --to bottom; fi
        remote wait '=production'
        remote wait 'Failed: v2.4.0'
        remote wait '=Open Job'
        remote wait '=Try Again'
        if [ "$work" = '=Work' ]; then
            remote press '=Try Again'
            remote wait 'Started again.'
            remote press '#BackButton'
            remote wait '1 failed' 5 || remote scroll --to bottom
            remote wait '1 failed'
        fi
        ;;
    empty)
        remote wait 'No deploys yet'
        ;;
    failed)
        remote wait 'Could not read deploys'
        remote wait 'Scratch forge unavailable'
        remote press '=Try Again'
        remote wait 'Could not read deploys'
        ;;
    stale)
        remote wait 'Could not update this page'
        remote wait 'Last update'
        remote scroll --to bottom
        remote wait 'Failed: v2.4.0'
        ;;
    *)
        exit 2
        ;;
esac
