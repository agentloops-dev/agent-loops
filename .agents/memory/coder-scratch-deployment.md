---
name: coder-scratch-deployment
description: How to run a scratch Coder v2.39.7 on this Mac without Docker, and the API facts it taught (#9829)
metadata:
  type: project
---

A scratch Coder for a live check (#9829, 2026-12-18): the darwin-arm64 `coder` from the GitHub release, and an arm64 PostgreSQL 16 from Maven Central (`io.zonky.test.postgres:embedded-postgres-binaries-darwin-arm64v8`, a .txz in the jar). Coder's built-in PostgreSQL is x86 and this Mac has no Rosetta ("bad CPU type"). Run `coder server --postgres-url … --http-address 127.0.0.1:<port> --access-url http://127.0.0.1:<port> --oauth2-provider-enable`, all in one /tmp folder, under the build lease. `Go/internal/coderconnect/live_test.go` runs the connect against it (CODER_LIVE_URL, CODER_LIVE_OWNER, CODER_LIVE_MEMBER; build the test binary with `scripts/go.sh test -c`, because go.sh clears the environment). Stop the server by PID: `pkill -f` with the folder's path misses the relative `./dl/coder`.

What v2.39.7 does that a fake would not show:
- `POST /api/v2/authcheck` on a workspace is false without `organization_id`, even for the owner's session.
- A scoped key (operate set) can't read or delete its own key (`/users/me/keys/{id}` gives 404): its scopes and expiry are unknown, and it can't revoke itself.
- A session key's scopes read `["coder:all"]`.
- The OAuth consent form's CSRF check takes plain http for https: a scripted POST needs `Sec-Fetch-Site: same-origin`, and the form's token is HTML-escaped (`&#43;`).
- An OAuth access token works in `Coder-Session-Token`, so the coder-api preset takes it as it is.

- A template for create checks needs no agent or Docker (#9830): a `main.tf` with only the `coder/coder` provider, `data "coder_workspace"` and a `coder_parameter`; the owner pushes it with `coder templates push <name> -d <dir> -y` (Coder downloads Terraform itself). Builds succeed in seconds. `TestLiveCoderCreate` takes CODER_LIVE_TEMPLATE (its name).
- The workspace-quota route is premium: on Community it is refused, so there is no quota.
- `TestLiveCoder` (the connect) needs `--oauth2-provider-enable`; without it, it fails at its first check.

**Why:** the #7801 screens and later Coder lanes need a live deployment, and each lost time on these.
**How to apply:** start from this recipe and the live test; delete the folder when done. See [[go-tests-on-the-mac-host]].
