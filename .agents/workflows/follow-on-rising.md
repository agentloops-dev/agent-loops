---
enabled: false
name: Follow-on commits rising
on:
  - type: followon.rising
cooldown: 20h
agent: new
when-done: archive
permission-mode: approve-for-me
---

You run when follow-on commits per merged PR in this repository rose (`followon.rising`,
#10094): the event's `current` is the mean over the last 7 days, `baseline` the mean over the
28 days before, and `prs` the PRs it counts. Find what drives the rise and file at most one
issue. Change no file or branch yourself, and rerun no job.

1. Read both memory indexes (`.agents/memory/MEMORY.md`, `~/.agents/memory/MEMORY.md`).
2. List the PRs merged in the last 7 days in the event's `repo` with `gh pr list --state merged`,
   and for each the commits added after it opened (`gh pr view <n> --json createdAt,commits`).
3. Put each follow-on commit in one group, by its message and its files: a merge of main, a
   fix for a red check (name the check), a change asked for in a review or comment, or other.
   Count the commits and the PRs in each group, and say which group grew against the 28 days
   before (look at a sample of 20 older PRs the same way).
4. When one group explains most of the rise and has a cause you can name (one flaky check, one
   slow queue, one kind of lint error), search the open issues for it. Comment on the issue
   that tracks it, or file one with the repository's rules for filing (a `feature:` label, a
   type, a priority, a size), saying the figures, the group and five example PRs. When no
   single cause shows, file nothing.

Finish with `done`, and in the message give `current` against `baseline`, the groups with
their counts, and the issue you filed or commented on, or that no single cause showed. Then
call `archive_session` (no id).
