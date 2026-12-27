---
name: helper-limits-refuse-another-machine-start
description: "start_session refuses a lane at the project's total (N of M), across every machine; read the refusal's own numbers"
metadata:
  type: project
---

In the 24 hours to 2026-12-06, `start_session` refused 11 calls in 4 sessions
with "5 of 5 sessions started by sessions not yet archived" and "3 of 3 sessions
started by sessions running" (one folder showed "8 of 5" and "7 of 3", another
"13 of 5"). Each refusal named the sessions that held the places, on
machine-61 and in the folder.

**Why:** a project's limit is one total across all its folders and machines
(#8321), so starting on another machine finds no room. Since #10659 the
folder's `helpers.mostNotArchived` in `.agents/folder.json` (40 here) is the
total that applies, but the project's admission is shared by every folder and
machine, so that number alone does not tell a lead what is free.

**How to apply:** read the refusal's own "N of M" and the sessions it names.
Archive one of your lanes with `archive_session` once its work is merged or
abandoned before starting another, and do not expect a different machine to have
a place. Since #8784 the refusal reads "N of M sessions not yet archived" and
counts every session not archived, a person's and a lead's too; there is no
running limit (#8542). Related: [[approval-waits-hold-places]].
