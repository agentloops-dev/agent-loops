#!/bin/bash
# Run with the scratch Remote in -fakeWork ready, empty or failed mode.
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

open_page() {
    local title="$1"
    label() {
        remote find "$title" | sed -nE 's/^button "('"$title"'[^"]*)" .*/=\1/p' | head -1
    }
    local target
    target="$(label || true)"
    if [ -z "$target" ]; then
        if remote find '=Plan' >/dev/null; then
            remote scroll '=Plan' --to bottom
        else
            remote scroll --to bottom
        fi
        remote wait '=Team'
        target="$(label || true)"
    fi
    if [ -z "$target" ]; then
        remote tree 30
        return 1
    fi
    remote press "$target"
}

open_page Messages
case "${1:-ready}" in
    ready)
        remote wait 'harbor-dev'
        remote wait '2 unread'
        if ! remote find 'App Store review'; then remote scroll --to bottom; fi
        remote wait 'App Store review'
        ;;
    empty) remote wait 'No messages' ;;
    failed)
        remote wait 'Could not update messages'
        remote press '=Try Again'
        remote wait 'Could not update messages'
        ;;
    *) exit 2 ;;
esac

if [ "$work" = '=Work' ]; then
    remote press '#BackButton'
    remote gone 'harbor-dev' 15
fi
open_page Docs
case "${1:-ready}" in
    ready)
        remote wait 'Harbor runbook'
        remote press 'Harbor runbook'
        remote wait 'Check the tide API first.'
        ;;
    empty) remote wait 'No docs' ;;
    failed) remote wait 'Could not update docs' ;;
esac
