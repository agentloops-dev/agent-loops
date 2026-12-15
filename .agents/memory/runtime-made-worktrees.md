---
name: runtime-made-worktrees
description: "OpenCode makes its own worktrees under the app's runtimes/opencode/data/opencode/worktree; the agent record names none; agentsd sweeps them on archive (#9185)"
metadata:
  type: project
---

OpenCode makes a lane's worktree with its own tool, in `~/Library/Application Support/Agents/runtimes/opencode/data/opencode/worktree/<id>/<name>` (a linked worktree of the folder's repo). The agent's record has `worktree: null`, so the archive sweep (#3726) and `scripts/free-disk.sh` (only `.agents/worktrees`) do not see it. One archived lane left 16 GB there on 2026-12-10.

**Why:** a disk that fills within a day (#9185).

**How to apply:** since #9185, agentsd sweeps the worktrees in `runtimes/` when an agent is archived or deleted. It removes a clean worktree and keeps its branch. For a worktree with uncommitted changes, it removes only the build output. It keeps a worktree while an agent of that runtime is live in the repo. When you measure disk, look there too. Leaked scratch run-app processes keep a worktree "in use" (#9188).
