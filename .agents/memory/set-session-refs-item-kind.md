---
name: set-session-refs-item-kind
description: "set_session_refs takes itemKind \"issue\" or \"pullRequest\"; \"pr\" and \"pull_request\" are refused as an unknown kind"
metadata:
  type: project
---

In the 24 hours to 2026-12-06, 11 `set_session_refs` calls in 6 sessions sent
`itemKind` `pr` or `pull_request`. Each was refused with "Unknown work ref item
kind." The tool accepts only `issue` and `pullRequest`
(`Go/internal/agentsd/sessionrefs.go`), but the schema in
`Packages/Wire/app-tools.json` declares `itemKind` as a plain string and names
neither value, so nothing tells an agent which ones work.

**Why:** the near-miss names are the ones a person writes (`pr`,
`pull_request`), and the refusal does not repeat the valid values.

**How to apply:** pass `itemKind: "pullRequest"` for a pull request and
`"issue"` for an issue, with `provider`, `instance`, `scopeKind: "repository"`,
`scopeID: "<owner>/<repo>"` and `itemID`.
