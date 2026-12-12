#!/bin/bash
# Use the scratch iPhone Remote with --fake -- -fakeWork ready.
set -euo pipefail

walk="$(dirname "$0")/../../.agents/skills/run-app/scripts/walk.py"
remote() { "$walk" remote "$@"; }

remote wait 'Lay the remote out for a phone' 45
remote wait '=Work'
remote press '=Work'
remote wait 'Timeline, 1' 35
remote scroll 'Timeline, 1'
remote press 'Timeline, 1'
remote wait 'Ship the Harbor dashboard'
if remote find '=Show as Table'; then
    remote press '=Show as Table'
fi
remote wait 'Closed, 1 of 2'
remote wait 'Forecast end'
remote press '=Show as Timeline'
remote wait '1 of 2 done'

remote press '#BackButton'
remote scroll 'Goals, 1'
remote press 'Goals, 1'
remote wait 'Make requests easy to find'
remote press 'Make requests easy to find'
remote wait 'Put open requests on the dashboard'
remote press '#BackButton'
remote press '#BackButton'

remote scroll 'Lanes, 1'
remote press 'Lanes, 1'
remote wait 'Dashboard delivery'
remote press 'Dashboard delivery'
remote wait 'Build the dashboard in small changes'
remote press '#BackButton'
remote press '#BackButton'

remote scroll 'Pull requests, 1 open'
remote press 'Pull requests, 1 open'
remote wait 'Show the request count'
remote press '#BackButton'

remote scroll 'Issues, 1 open'
remote press 'Issues, 1 open'
remote wait 'Add a summary of open requests'
remote press 'More filters'
remote wait '=Label'
remote wait '=Assignee'
