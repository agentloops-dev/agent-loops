---
name: no-feature-flags
description: Alex 2026-12-20 - no per-person feature flags and no design gates for new work; land thin slices that are on for everyone; AGENTS.md and epic-lifecycle still say otherwise until #10029
metadata:
  type: project
---

On 2026-12-20 Alex said in two sessions that feature flags add complexity and are not useful.
In a design session, an agent proposed a design epic with gates (D1, D2) and a flag, as the
`epic-lifecycle` skill says; Alex said no gates and no flag, and that each item is a thin slice.
#9990 removes the existing flags and the Features settings page from all three clients.

**Why:** a flag hides finished work and adds code paths and settings to keep; the features work
when they land.

**How to apply:** plan and build new features as thin slices with no flag and no separate design
gates, unless Alex asks for them. The `AGENTS.md` line for #7037 ("the flag stays until the port
is done") and `epic-lifecycle` stages 6, 7 and the port stage still say to use a flag; #10029
proposes the change and waits for Alex. Until it lands, follow Alex's choice, and say so in the
epic.
