---
name: Ship after PR merge
on:
  - pr.merged
agent: standing
cooldown: 4h
runs-on: [8AB85821-9D24-59CE-9737-8FC556923733]
when-done: archive-allowed
permission-mode: approve-for-me
---
For each merged pull request, ship the app from main and install to the Mac. First check the operating system with `uname -s`: if it is not `Darwin`, stop before you reset anything, send no notification, and end the run with the report "Skipped: this host is not macOS (#10083)". Otherwise fetch origin, reset the main checkout to origin/main (clean tree), and run from the main checkout (not a worktree). Use the ship-app skill at `.agents/skills/ship-app/SKILL.md`. Follow the skill and run `.agents/skills/ship-app/scripts/ship.sh` (or `.claude/skills/ship-app/scripts/ship.sh` if needed). Lease the shared resource `build` before the build and release it as soon as the script ends. The script installs the Mac app by default; do not pass `--no-mac`. Run unattended: do not ask the user any questions and do not wait for them. Install the Remote on the paired iPhone and iPad if they are available. If a paired device is unavailable because it is asleep, off Wi-Fi or unplugged, skip it and continue (do not retry in a loop). Report the merged pull request, which devices were installed/skipped, and the ship result.

When the ship ends, send Alex one notification with the `notify` tool, before you end the run:
- Title: what happened, for example "Software update installed" or "Software update failed".
- Body: the merged pull request number and title (all of them, when the cooldown held several), the short commit of main that was shipped, and which of the Mac, iPhone and iPad got the update and which were skipped.
Send it also when the ship fails, and say what failed. Send only one notification for each run. If `notify` says no notification can go now, do not wait for it; put that in the report.
You decide when to archive this session (`when-done: archive-allowed`, #10456). When the ship succeeded and nothing is left for Alex to see, call `archive_session` with no id and end the run **Complete**; the next merge starts a new session. When the ship failed, do not archive: end the run **Partly done**, so the next run comes to this session and knows what failed.
