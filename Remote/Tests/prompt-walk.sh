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
