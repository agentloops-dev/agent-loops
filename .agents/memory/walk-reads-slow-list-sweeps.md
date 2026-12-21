---
name: walk-reads-slow-list-sweeps
description: Every walk read of the accessibility tree (find, tree, press, a sweep's TEXT) makes later scrolls of a SwiftUI List slower; time a sweep with no TEXT on a fresh launch
metadata:
  type: reference
---

Measured on #10079 (500-session quiet sidebar, 1150 × 850, 2026-12-20): on a fresh launch with no
reads, a 40 pt sweep is 2 hitches / 333 steps, 4.4 ms median, with accessibility on or off. A
sweep given TEXT (`walk scroll TEXT --sweep 40`) reads the whole tree first and is 19 ms / 190
hitches; each later read adds more (26 ms, then 64 ms), and turning accessibility off does not
clear it. SwiftUI keeps an accessibility node for every row it was asked about and moves all of
them at each step (`AccessibilityViewGraph.needsUpdate`, `PropertiesTransform`).

**How to apply:** for a scroll timing with no reader, launch fresh, open the window with menu +
one press, and run `walk scroll --sweep 40 --window …` with no TEXT. Use
`--app-arg --walk-no-accessibility` / `ACCESSIBILITY=off scripts/perf-window.sh` for no client at
all. Report a sweep after reads as "with an accessibility reader", not as the plain cost.
Related: [[walk-socket-in-process-walks]].
