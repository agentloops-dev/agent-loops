---
name: lock-join-cards-are-in-a-project-window
description: A scratch Mac window draws machine-lock join cards (iPad, browser, host) only in a project window, and folds a browser's card to one line
metadata:
  type: reference
---

On a fresh scratch root (#10079, 2026-12-20) the Welcome window showed no join card for a paired
iPad, the scratch host or headless Chrome: `walk.py ROOT press "=Compare Digits"` found nothing,
and the web measure stalled at "Approve this device on another of your devices". The cards are in
the project sidebar's account cards. A browser's card is folded to one line, "Chrome on … asks to
join your devices.", until it is pressed.

**How to apply:** after `launch.sh`, open the project (`walk.py ROOT menu File "Open Project…"`,
then press "NAME, project,") and press with `--window " · NAME"`: the folded line, then
"=Compare Digits", then "=Approve". Turn on a client flag for every client with
`rpc.py ROOT call preferences/set '{"flag:dot-rows": true}'`. Related: [[remote-walk-machine-lock]].
