---
name: show-file-opens-only-inside-the-agent-folders
description: "show_file refuses a path outside the agent's folder and worktrees; write a draft into the worktree, not /tmp"
metadata:
  type: project
---

In the 24 hours to 2026-12-06, 5 sessions had `show_file` refused with "Outside
this agent's folders (<worktree>)". Every one passed a draft under `/tmp`
(`/tmp/spec8584/comment.md`, `/tmp/s8581-cards/comment.md` and the like).

**Why:** only the agent's own folder and its worktrees are readable, so a report
or a comment drafted in `/tmp` cannot be shown.

**How to apply:** write a spec, report or comment draft inside your worktree (an
ignored `build/` folder is fine) and give `show_file` that path. Related:
[[browser-screenshots-land-in-the-main-checkout]].
