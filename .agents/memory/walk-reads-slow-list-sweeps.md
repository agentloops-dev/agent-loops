---
name: walk-reads-slow-list-sweeps
description: Every walk read of the accessibility tree (find, tree, press, a sweep's TEXT) makes later scrolls of a SwiftUI List slower; time a sweep with no TEXT on a fresh launch (Mac and Remote)
metadata:
  type: reference
---

Measured on #10079 (500-session quiet sidebar, 1150 × 850, 2026-12-20): on a fresh launch with no
reads, a 40 pt sweep is 2 hitches / 333 steps, 4.4 ms median, with accessibility on or off. A
sweep given TEXT (`walk scroll TEXT --sweep 40`) reads the whole tree first and is 19 ms / 190
hitches; each later read adds more (26 ms, then 64 ms), and turning accessibility off does not
clear it. SwiftUI keeps an accessibility node for every row it was asked about and moves all of
them at each step (`AccessibilityViewGraph.needsUpdate`, `PropertiesTransform`).

The iPad pays far less: on the same seed (26,159 pt list), 1 hitch / 632 steps at 5.9 ms with no
read, and 1 hitch at 7.1 ms after one `walk remote tree`.

**How to apply:** for a scroll timing with no reader, launch fresh and run `walk scroll --sweep 40`
with no TEXT (Mac: `--window …`, after menu + one press; Remote: it takes the scroll view with the
most to scroll, found from the views). Wait for the Remote's list with its `perf first-list` log
line, not `walk wait`. Use `--app-arg --walk-no-accessibility` / `ACCESSIBILITY=off
scripts/perf-window.sh` for no client at all on the Mac. Report a sweep after reads as "with an
accessibility reader", not as the plain cost. Related: [[walk-socket-in-process-walks]].
