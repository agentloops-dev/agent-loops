---
name: docs-pages-cannot-link-the-repo
description: scripts/docs-check.py refuses any github.com/agentloops-dev/agent-loops link in docs/ (#1064); cite "#N comment <id>" as text
metadata:
  type: project
---

`scripts/docs-check.py` fails a page under `docs/` that links to `github.com/agentloops-dev/agent-loops` (or the old `alexec/Agents`) as "a link into the private repository (#1064)", also an issue comment link. Found on #8590, 2026-12-06, when a task asked for links to #8556 comments in `docs/reference/design-system.md`.

**Why:** the rule predates the repository going public and is still enforced in CI.

**How to apply:** in a docs page, cite an issue as `#N` and a comment as `#N comment <id>` in plain text; put the real links in the PR body or the issue. Run `python3 scripts/docs-check.py` before pushing a docs change.
