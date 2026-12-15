#!/bin/bash
# Run in a scratch Remote launched with --fake -- -fakePromptBar YES, on New Session.
set -euo pipefail

walk="$(dirname "$0")/../../.agents/skills/run-app/scripts/walk.py"
remote() { "$walk" remote "$@"; }

remote wait 'What the new agent should do'
remote wait '=Dictate'
remote wait 'Reach, This folder'
remote press 'Reach, This folder'
remote set 'Folder path' '/tmp/remote-prompt-walk'
remote press '=Add Folder…'
remote press '=Cancel'
remote wait 'Reach, This folder'

remote press 'Reach, This folder'
remote set 'Folder path' '/tmp/remote-prompt-walk'
remote press '=Add Folder…'
remote press '=Done'
remote wait 'Reach, 2 folders'

remote press 'Charge to,'
remote wait 'Check the prompt bar'
remote set 'Search issues and epics' 'no matching issue'
remote wait 'No open issues match.'
remote set '=no matching issue' 'failed'
remote wait 'Could not read the scratch issues.'
remote wait '=Try Again'
remote set '=failed' 'prompt bar'
remote wait '=Check the prompt bar'
remote press '=Check the prompt bar'
remote press '=Done'
remote wait 'Charge to, #42'
