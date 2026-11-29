---
type: goal
ref: dependable-unattended-work
---

# Make unattended work dependable

## Intended outcome

Agent Loops preserves work when a connection drops or a machine restarts. When
work needs help to continue, the person can see what stopped and resume from the
work already saved.

## Success criteria

- Disconnect a client while an agent is working. On reconnect, the client shows
  the same session, the saved transcript, and the current state.
- Restart an agent machine during work. The session either resumes or shows the
  reason it stopped and a way to continue. The saved transcript and worktree
  changes are available.
- Restore a server backup to a replacement machine for the same owner. The
  restored sessions include their saved transcripts.
- When a failure needs action, a person can find the affected session and
  failed step. They can continue from the last saved state without repeating
  completed steps.

## Supporting decisions

- [Product direction: availability and recovery](../../docs/explanation/direction.md#availability-and-recovery)
- [Server backup and restore](https://github.com/agentloops-dev/agent-loops/issues/1815)
