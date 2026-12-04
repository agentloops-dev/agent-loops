---
name: fix-main-root-cause-handoff
description: Fix main files a priority bug for the standing bug lane to pick up from its query
metadata:
  type: project
---

On 2026-11-21, Fix main and the standing bug lane (#4207) both started lanes for
#6603 and #6619. This caused duplicate work.

File the quarantine bug with `bug`, `priority:medium`, no parent and no milestone.
Put the quarantine PR link and probable cause on the bug. The standing lead picks
it up from its query when it reaches that priority. If a separate message is
necessary, send it to the session that started the lead. A lead started by another
session accepts messages only from its starter (#1695, #7242).
