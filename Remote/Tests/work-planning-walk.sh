#!/bin/bash
# Use the scratch iPhone Remote with --fake -- -fakeWork ready.
set -euo pipefail

walk="$(dirname "$0")/../../.agents/skills/run-app/scripts/walk.py"
remote() { "$walk" remote "$@"; }

remote wait 'Lay the remote out for a phone' 45
remote wait '=Work'
remote press '=Work'
remote wait 'Pull requests, 1 open' 35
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
