---
name: lock-join-cards-are-in-the-main-window
description: A scratch Mac window draws machine-lock join cards (iPad, browser, host) at the top of the main window's sidebar, and folds a browser's card to one line
metadata:
  type: reference
---

Since #10019 (2026-12-22) the Mac has one main window; the Welcome window, Open Project… and the
old project windows are gone. The account cards (a device joining the machine lock, a sign-in, a
secret offer) are at the top of the main window's sidebar, under "New session", only while there
is one. A browser's card is folded to one line, "Chrome on … asks to join your devices.", until it
is pressed.

**How to apply:** after `launch.sh`, press in the main window: the folded line, then
"=Compare Digits", then "=Approve". Related: [[remote-walk-machine-lock]].
