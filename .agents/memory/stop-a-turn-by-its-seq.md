---
name: stop-a-turn-by-its-seq
description: A stop meant for one turn checks l.turnSeq under the same hold of l.mu as the stop (cancelTurn); a fake turn ends fast enough for the next turn to begin in a gap
metadata:
  type: project
---

A stop for one turn (a barge-in, #2375) must use `live.cancelTurn(seq)`, never a check of `l.inTurn && l.turnSeq == seq` and then `l.cancel()`. With a release of `l.mu` between the look and the stop, the turn that ended and the next turn's `resetForTurn` fit in the gap, and the stop sets `stopped` on the next turn. That turn then goes Running and Stopped/Cancelled, never Finished (#10712).

**Why:** `TestVoiceModeTextGoesBeforeTheWords` timed out under -race load with "answered true, heard the second end false" and an idle daemon. A forced gap (turn 1's wrap-up held 300 ms, the cancel waiting until turn 2 began) failed it every run; the seq check under the lock passed.

**How to apply:** an idle daemon and a lost Finished in a turn test can be a stale stop that landed on the next turn. Look for check-then-act on `live` state across an unlock. See also [[screen-lease-goes-at-turn-end]].
