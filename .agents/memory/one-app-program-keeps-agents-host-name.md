---
name: one-app-program-keeps-agents-host-name
description: Dragon Rider.app keeps Contents/MacOS/Agents Host and the legacy ZIP bundle names for signed upgrades.
metadata:
  type: project
---

Since #7868, the Mac app is `Dragon Rider.app`. Its bundle ID and the program
`Contents/MacOS/Agents Host` stay the same. The login items use that program path
inside the bundle.

The DMG contains `Dragon Rider.app`. The three update ZIPs keep their old file and
bundle names because older updaters look for both. After the update passes the
rollback period, the next host start can rename the installed bundle if the new
name is available. See `takeNewName` and `scripts/release-host.sh`.

Match the new and old names in scratch process checks. The run-app scripts show
how to match only the process for a specific scratch root.
