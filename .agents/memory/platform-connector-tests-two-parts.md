---
name: platform-connector-tests-two-parts
description: A platform connector's real-account test has two parts - local (scratch app, scratch control plane, tunnel, test credentials) first, then production on control.agentloops.dev
metadata:
  type: project
---

Alex, 2026-12-25 (#10531): a platform connector test (GitHub App, Slack, WhatsApp) runs in two parts.

1. **Local:** a scratch app and scratch control plane (run-app), a tunnel for the webhook URL, and test credentials (a test App on the agents' organisation, a scratch repository).
2. **Production:** only when part 1 passes, set the connector up on the live control plane (control.agentloops.dev) and run the same checks there.

**Why:** a fixture or scratch pass does not show that the hosted deployment works; production goes second so that a broken connector never reaches the live plane first.

**How to apply:** comment the results of each part, pass/fail per check, on the test issue. The issue is done only when both parts pass. A quick tunnel needs Alex's approval each time (see scripts/okta-walk.sh). Use a relay that passes only the webhook path.
