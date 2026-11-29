---
type: goal
ref: keep-runtime-choice-open
---

# Keep runtime choice open

## Intended outcome

A team can use agent runtimes from different vendors through the Agent Client
Protocol (ACP). If a runtime fails or reaches a usage limit, the team can continue
with another runtime.

## Success criteria

- In the same project, start a session with each of two ACP runtimes from
  different vendors. Send a prompt and read the response in both sessions.
- In a session on one runtime, save a file change and then interrupt a turn.
  Continue with another runtime in the same worktree. Confirm that it can use
  the saved work and conversation context to complete the task.
- When a runtime reaches its usage limit, the session can continue with an
  eligible runtime from the configured pool. The conversation shows which
  runtime took over and why.

## Supporting decisions

- [Supported runtimes and ACP options](../../docs/reference/runtimes.md)
- [Continue when a runtime reaches its limit](../../docs/how-to/keep-going-when-a-runtime-runs-out.md)
