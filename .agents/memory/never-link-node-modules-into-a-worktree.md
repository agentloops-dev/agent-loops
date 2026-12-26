---
name: never-link-node-modules-into-a-worktree
description: A symlink from a worktree's node_modules to the main checkout's lets an install in the worktree empty the main checkout's packages
metadata:
  type: feedback
---

Do not link `node_modules` in a worktree to the main checkout's. An install in the worktree (then `npm ci`, run by the `AgentsHost` build's web step, which went with the web client in #10653) emptied the link's target, the main checkout's packages, and put a real folder in the worktree (#5137, 2026-11-12). Any install in the worktree can do the same.

**Why:** the main checkout lost every package until an install ran there again.

**How to apply:** in a worktree with no packages, run `scripts/pnpm.sh install --frozen-lockfile` at its root (pnpm's store is shared, so it takes seconds). If a link was made, repair the main checkout with the same install there.
