#!/bin/bash
# Start the scratch Remote with --fake -- -fakeWork project-link.
# On iPad, pass the Work rail button’s accessibility label.
set -euo pipefail

walk="$(dirname "$0")/../../.agents/skills/run-app/scripts/walk.py"
remote() { "$walk" remote "$@"; }

remote wait '=Projects' 35
remote press 'Agents'
work_tab="${1:-=Work}"
remote wait "$work_tab"
remote press "$work_tab"
remote wait 'Next, 0 ready' 35
remote scroll 'Next, 0 ready'
remote press 'Next, 0 ready'
remote wait 'Lighthouse#88' 35
remote press 'Lighthouse#88'
remote wait 'Open the Lighthouse API'
remote wait 'Back to Agents'
remote press 'Back to Agents'
remote wait 'Ship the Harbor dashboard'
remote wait 'Lighthouse#88'
