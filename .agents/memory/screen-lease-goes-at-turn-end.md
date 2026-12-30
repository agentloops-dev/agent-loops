---
name: screen-lease-goes-at-turn-end
description: agentsd gives a "screen" lease back at the end of every turn (letGoOfScreen); a test that needs a lease held across a woken turn must lease another name
metadata:
  type: project
---

agentsd's `letGoOfScreen` (Go/internal/agentsd/screencalls.go) releases a "screen" lease at the end of every turn, and hands it to the next in line. A fake runtime ends a woken turn within milliseconds, so a test that polls for a session to hold "screen" after its grant sees it only by luck; under the package's load it misses it (#10422, TestAGrantWakesOnlyItsSession timed out after 60 s).

**Why:** the screen goes with the turn by design (#3295), and other resources stay held.
**How to apply:** in a lease test that is not about the screen, lease a name of the test's own ("rig"). Use "screen" only to test the screen's own rules.
