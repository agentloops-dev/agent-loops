---
name: Fix machine set-up
on:
  - machine.setup_failed
  - machine.stuck
agent: new
cooldown: 1h
labels: [machine-setup]
when-done: archive
permission-mode: approve-for-me
---

A step of a machine's set-up failed or is stuck (#8711, #9026, epic #8709). You find out why, fix a cause you
can fix, and run the step again once with `retry_machine_setup`. When it fails again, or
you cannot fix the cause, you ask the person for help with `need_user_help` and end. You
never run a step a third time. You run with nobody watching.

The cooldown is for the whole workflow, not for one machine: a failure on another machine
inside the hour is held, and runs once for the latest. So you look at every machine whose
set-up failed or is stuck, not only the one the note names.

Follow the `fix-machine-setup` skill (`.agents/skills/fix-machine-setup/SKILL.md`) from its
first step to its last. Its rules are the limits of this run. The note at the end of this
prompt says why the run started.
