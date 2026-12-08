---
name: Recover a stopped machine
on:
  - machine.stopped:
      by: provider
agent: new
cooldown: 15m
labels: [machine-recovery]
when-done: archive
permission-mode: approve-for-me
---

A machine stopped, and no agent's tool call stopped it (#8712, epic #8709). It can be a spot
reclaim or a crash at its provider, and then the work on it stopped in the middle. It can
also be a stop that a person or Dragon Rider asked for: from the window, the web page, or
after the machine was idle. You find out which. When its provider stopped it alone, you start
it again once, wait until it is back, and make sure the sessions that ran there carry on.
When it does not come back, you ask the person for help with `need_user_help` and end. You
run with nobody watching.

The cooldown is for the whole workflow, not for one machine: a stop of another machine
inside the 15 minutes is held, and runs once for the latest. So you look at every machine
that is stopped, not only the one the note names.

Follow the `recover-stopped-machine` skill (`.agents/skills/recover-stopped-machine/SKILL.md`)
from its first step to its last. Its rules are the limits of this run. The note at the end of
this prompt says why the run started.
