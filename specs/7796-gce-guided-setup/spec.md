# Guided Google Compute Engine set-up: connection and data model

Status: design for [#7796](https://github.com/agentloops-dev/agent-loops/issues/7796), child of epic #7793. **Alex approved the data model** (https://github.com/agentloops-dev/agent-loops/pull/8534#pullrequestreview-6205740242). Extends the DigitalOcean pilot (#6070: `Go/internal/provideroauth`, `controlplane/providers/oauth.go`, `docs/how-to/set-up-a-cloud-machine-provider.md`) and the existing `gcp-compute-api` preset (#1346, `workspacecommands/presets.go`).

Clients: Mac MVP, then web (tier Mac + web; `remote: tier mac+web`). Principle 1 and 6 of `docs/explanation/direction.md` apply: the web page does all of it with no Mac, and the control plane never holds a reusable credential.

## 1. What exists today

`gcp-compute-api` takes `{project, zone, label, user, sshKeys}` and one secret, `GOOGLE_SERVICE_ACCOUNT_KEY` (a JSON key). The carrier signs a JWT with the key for a one-hour access token (`https://www.googleapis.com/auth/compute`), lists VMs that carry `label`, starts, stops, and, with a New Machine form, creates and deletes VMs whose startup script makes the `agents` user, takes keys from the `agents-ssh-keys` metadata, installs Dragon Rider and runs `root.sh` (#7154). The person today makes the project, enables the API, makes a service account with a custom role, downloads a key, then types project, zone and label. Many organisations forbid keys (`iam.disableServiceAccountKeyCreation`).

## 2. Connection: four ways, one provider record

| Method (`credential.method`) | Who it suits | What the person does | What the carrier keeps |
| --- | --- | --- | --- |
| `oauth` (guided, default) | Anyone with a Google account that can use the project | **Connect Google…**: browser consent, loopback/hand-back with PKCE, as DigitalOcean | Refresh token + short access token, in the carrier's provider secrets |
| `attached` | The carrier is itself a Compute Engine VM (or GKE, Cloud Run) | Nothing: the carrier asks the metadata server for a short token of the VM's service account | Nothing |
| `federation` | Organisations with workload identity federation | Choose a **credential configuration file** (`external_account` JSON: names a pool, a provider, a subject-token source; holds no secret) | The file; tokens are short-lived (STS, optional impersonation) |
| `serviceAccountKey` (fallback) | Existing providers, accounts that block OAuth apps | Paste the JSON key (today's form) | The key |

Decided: guided connection is **user OAuth with the narrowest scopes**, not a generated service account, because creating a service account and key needs `cloud-platform` and an admin role, and many organisations forbid keys. The person's own IAM roles still bound what the token can do. Alex can overrule.

Decided: scopes are `https://www.googleapis.com/auth/compute` (VMs, disks, networks) and `https://www.googleapis.com/auth/cloudplatformprojects.readonly` (list the projects for the picker), plus `openid email` (name the account). Never `cloud-platform`. Alex can overrule.

Decided: Agent Loops does **not** enable the Compute Engine API, make roles, change firewalls or make service accounts in the MVP; when one is missing it shows the exact admin action (§5), because each needs a wider scope than the connection holds. Alex can overrule.

Decided: workload identity federation is supported by accepting a credential configuration file (the carrier uses Google's own `external_account` flow); Agent Loops does not make pools or providers for the person in the MVP, because that needs `iam.workloadIdentityPools.create` and an identity provider the carrier does not have. A later spike can make the control plane or carrier an OIDC issuer. Alex can overrule.

The attached token has the VM's **access scopes**, not only its roles: the VM must have `compute` (or `cloud-platform`) in its scopes, and the account name comes from `…/service-accounts/default/email`, not from the token (its `tokeninfo` has no email). The metadata server refuses a call without `Metadata-Flavor: Google` (403).

Decided: `attached` is detected, not chosen: when the carrier reaches `metadata.google.internal`, Connect offers **Use this machine's identity (`name@project.iam`)** above the Google sign-in. Alex can overrule.

**Credential order on the Connect step:** attached identity (if present), then **Connect Google…**, then under **Use another way**: a credential configuration file, then a service account key.

**Known risk (needs Alex or an agent with the Google console):** Google treats `compute` as a sensitive scope. An OAuth client for it needs **app verification** to leave the "Testing" state; in Testing, refresh tokens last 7 days and only listed test users can sign in. The agents already run one production OAuth app (`loops-videos`, #1793), so the route is known. Client type is Desktop with a loopback redirect plus the hand-back URL used by DigitalOcean (`connections.HandBackURL`); Google issues a client secret for it that Google itself says is not confidential, and the token call still sends it. It is the **public client id and secret** in the repo, like `DigitalOceanClientID`. Until verified, the Connect step says "Google shows a warning because Agent Loops is not verified yet" and the service-account key stays the dependable path. **Alex decided (2026-12-05, on #8534):** the MVP ships the service-account key and attached identity first; Google's app verification (brand, privacy policy, domain `agentloops.dev`) comes later, in its own task, and guided OAuth shows the unverified warning until then.

## 3. Data model

### 3.1 Provider record (control plane, `ProviderRecord`)

Existing fields stay. `OAuthConnection{account, team}` generalises to a **`Credential`**:

```json
"credential": {
  "method": "oauth | attached | federation | serviceAccountKey",
  "account": "alex@example.com",        // oauth: the email; attached/key: the service account email
  "state":  "connected | disconnected | scope_missing | api_disabled | permission_denied | billing_disabled",
  "checkedAt": "2026-12-05T10:00:00Z"
}
```

- `oauth` (DigitalOcean's) reads as `credential.method = oauth` with `team` carried over for DigitalOcean; Google leaves it empty. A record with only the old `oauth` field is read as the new shape (the `Extra` mechanism writes back what an older build did not know). No secret ever sits in the record.
- `Commands` (the preset config) keeps `{preset: "gcp-compute-api", project, zone, label, user, sshKeys}`; **`label` defaults to `agents-<providerId8>`**, so each provider owns its VMs.
- Bounds: the record is one of the provider records (record limit in `recordlimit_test.go`); `credential` adds at most 300 bytes. `state` and `checkedAt` are derived from the last list and may be dropped and rebuilt.

### 3.2 Secrets on the carrier (`~/.agents-secrets/provider-secrets.json`, `providers.Secrets`)

| Name | Method | Holds |
| --- | --- | --- |
| `GOOGLE_OAUTH_REFRESH_TOKEN` | oauth | the refresh token |
| `GOOGLE_OAUTH_ACCESS_TOKEN`, `GOOGLE_OAUTH_EXPIRES_AT`, `GOOGLE_OAUTH_SCOPE` | oauth | the cached access token, expiry, granted scopes |
| `GOOGLE_CREDENTIAL_CONFIG` | federation | the `external_account` JSON (no secret inside, but kept with the rest) |
| `GOOGLE_SERVICE_ACCOUNT_KEY` | key | today's key |

The `provideroauth.Flow` gains Google's endpoints (`accounts.google.com/o/oauth2/v2/auth`, `oauth2.googleapis.com/token`, `…/revoke`) and `access_type=offline&prompt=consent` so a refresh token is always returned. Access path: only the carrier's daemon reads and writes it; the control plane sees secret *names* (`SecretNames`), as for DigitalOcean. Bound: the existing per-provider secrets limit; at most 5 names per provider here. Removing the provider revokes the grant (`/revoke`) and deletes these names; a failed revoke is logged, the names are still deleted, and the card says to remove the app under *Google Account ▸ Security ▸ Third-party access*.

### 3.3 In-flight state (bounded, in memory)

- Control plane: `oauthStarts` (state → machine, person, preset, provider id), 10 minutes, swept on each `put` (existing).
- Carrier: PKCE verifier by state, 10 minutes (existing).
- Set-up progress (§4) is kept on the carrier per VM it is making: at most 20 entries, aged out after 24 hours once done. It is rebuilt from Compute Engine (labels, `status`) if lost.

### 3.4 Credential state machine

```
(none) -start-> connecting -finish ok-> connected
connecting -deny/expired(10m)-> (none)   [or the previous state, when reconnecting]
connected -list refused: invalid_grant-> disconnected -Reconnect-> connecting
connected -403 SERVICE_DISABLED-> api_disabled -Check Again ok-> connected
connected -403 forbidden (IAM)-> permission_denied -Check Again ok-> connected
connected -403 ACCESS_TOKEN_SCOPE_INSUFFICIENT-> scope_missing -Reconnect-> connecting
connected -billing off (create refused)-> billing_disabled -Check Again ok-> connected
any -Remove-> (record forgotten, grant revoked)
```

The states are read from the bodies proved live in §9: `api_disabled` from `error.details[].reason == "SERVICE_DISABLED"` (Compute also sends `errors[].reason == "accessNotConfigured"`, other APIs do not); `permission_denied` from a 403 with `errors[].reason == "forbidden"` and no `details`, whose message `Required '<permission>' permission for '<resource>'` names the missing permission for **Copy Message for Admin**; `scope_missing` from `ACCESS_TOKEN_SCOPE_INSUFFICIENT`; a bad or expired token is a 401. An API that is off answers `SERVICE_DISABLED` before IAM is checked, so W-G3 shows the API step first.

`invalid_grant` has several causes (revoked, 7-day Testing expiry, password reset, Workspace session length, 6-month disuse): the card says "Google stopped the connection. Reconnect to start and stop its VMs."

## 4. Flow and wireframes

Same three steps as DigitalOcean (Connect, Choose a machine, Set up). Only the differences are drawn.

```text
W-G1  Connect (step 1 of 3)
│ ● Connect ──── ○ Choose a machine ──── ○ Set up              │
│ Connect your Google account. Your browser opens Google:      │
│ choose the account and Allow.                                │
│              [ Connect Google… ]                             │
│ Keeps the connection  [Alex’s Mac ▾]  (token stays there)    │
│ ▸ Use another way (credential file, service account key)     │
```
```text
W-G2  Choose a project and a machine (step 2 of 3)
│ ✓ Connected as alex@example.com                  Disconnect  │
│ Project   [my-agents-project (123456789)          ▾]         │
│ ✓ Compute Engine is on · ✓ you can make VMs                  │
│ Zone      [us-west1-b (Oregon)                    ▾]         │
│ Machine   [e2-standard-2 · 2 vCPUs · 8 GB · about $49/month ▾]│
│ Name      [agents-1]                                         │
│ ▸ More options (image, disk size, label, ssh user, network)  │
│ Google charges about $49/month while the VM runs, and the    │
│ disk (about $2/month) while it exists. Delete it to stop.    │
│ [Back]                         [Cancel]   [Make VM]          │
```
```text
W-G3  Admin action needed (project step)
│ ⚠ Compute Engine is not turned on in “my-agents-project”.    │
│   [ Turn It On in Google Cloud ↗ ]       [ Check Again ]     │
│ ⚠ You can see this project but cannot make VMs. Ask an      │
│   admin for the role “Compute Instance Admin (v1)” and       │
│   “Service Account User”.  [ Copy Message for Admin ]        │
│ ⚠ This project has no billing account.  [ Open Billing ↗ ]   │
```
```text
W-G4  Set up (step 3 of 3)
│ ✓ Made an ssh key for Agent Loops                            │
│ ✓ Asked Google for VM agents-1 (us-west1-b, e2-standard-2)   │
│ ◌ Starting it…                                      0:35     │
│ ○ Installing Agent Loops                                     │
│ ○ Joining your control plane                                 │
│ ○ Checking that port 22 is open                              │
```

Project picker is filled from `cloudresourcemanager.googleapis.com/v1/projects?filter=lifecycleState:ACTIVE` (needs only `cloudplatformprojects.readonly`); the person may also type a project id. The picker shows at most 200 projects (paged, "Type to search" beyond). Zone and machine type lists come from `compute.zones.list` and `compute.machineTypes.list` for the project, nearest zone first (by the carrier's region guess), 12 recommended types, the rest under *More options*.

**Cost.** Compute Engine has no price call a scope this narrow can read. Show **"about $N/month"** from a table shipped with the build (`e2-small`, `e2-medium`, `e2-standard-2/4`, `n2-standard-2`, us-central1 on-demand, dated in the text), and the line *"Google bills the exact amount."* Other types show no price rather than a wrong one. Open: the Cloud Billing Catalog API (`cloudbilling.googleapis.com/v1/services/6F81-5844-456A/skus`) would give exact prices but needs `cloud-billing.readonly`; not asked for in the MVP.

**Join progress** is the existing machine set-up step list (#5353) fed by: `instances.insert` operation → `RUNNING` → startup script marker in serial port output is **not** read (needs `compute.instances.getSerialPortOutput`) → the host's first heartbeat. Port 22: after `RUNNING`, the carrier tries a TCP connect to the external address, and on failure shows **"Port 22 is closed on network ‘default’"** with the admin action `gcloud compute firewall-rules create agents-ssh --allow tcp:22 --target-tags agents-ssh` (copyable). The VM carries network tag `agents-ssh`. The MVP does not create firewall rules.

## 5. RPCs and external calls

No new control-plane method. Reused, with `gcp-compute-api` added to `oauthFlows`:

| Method | Change |
| --- | --- |
| `providers/oauthStart` / `oauthFinish` | accept preset `gcp-compute-api`; `ProviderOAuthStarted` unchanged |
| `providers/oauth` (control → carrier, `providers.oauth/1`) | `op: "start" \| "finish" \| "revoke"` as now; Google adds `ProviderOAuthCarried.account` = email |
| `providers/add` / `providers/update` | `credential` in the summary; `commands.project/zone/label` as today |
| `providers/create` + `workspace_options` | the options schema has `zone` and `machineType` enums with `x-costs`; the project is not in it (it is on the provider, chosen in step 2 and saved by `providers/update`) |
| `providers/discover` (#10602, providers.google/3) | with `provider` and `read`: `projects` (one page of 50, at most 200, `nextCursor` bound to the person and the provider for 10 minutes, `more` past 200) or `check` (`ProviderGoogleCheck`: state, action, page, message), read on the carrier as `providers/carry` `gcp_projects` and `gcp_check` (providers.carry/15) |
| `providers/carry` capability | `providers.oauth/1` hosts only; others show "update Dragon Rider on it first" (as DigitalOcean) |

Decided: **the project is on the provider, not in the New Machine options**, because the zone list depends on it and contract 1 has no dependent enums; a person with several projects adds a second provider. Alex can overrule.

External calls (all from the carrier, never the control plane):

| Call | Scope | When |
| --- | --- | --- |
| `POST oauth2.googleapis.com/token` (code, refresh), `/revoke` | n/a | connect, hourly refresh, remove |
| `GET openidconnect.googleapis.com/v1/userinfo` | `openid email` | account name |
| `GET cloudresourcemanager.googleapis.com/v1/projects` | `cloudplatformprojects.readonly` | project picker; the Cloud Resource Manager API must be on in the **OAuth client's own project** (the consumer project of a call with no project in its path), else every person gets `SERVICE_DISABLED`; an empty `{}` is a 200 (the person sees no project), so the picker also takes a typed project ID |
| `GET compute/v1/projects/P/zones`, `…/zones/Z/machineTypes` | `compute` | pickers; a 403 `SERVICE_DISABLED` (with `accessNotConfigured`) means the API is off in that project |
| `POST compute/v1/projects/P/zones/Z/instances?requestId=U` | `compute` | make VM |
| `GET/POST …/instances`, `…/start`, `…/stop`, `DELETE` | `compute` | as today |
| `GET …/instances`, `…/machineTypes` | `compute` | permission check: `testIamPermissions` needs a wider scope, so the connection proves read access with these two calls and reports create as unproven until the first make |

Permissions the connected person's roles need, smallest: Compute Instance Admin (v1) on the project (or the custom role from today's docs), and Service Account User on the VM's service account only when a VM is made with one (the MVP makes VMs with **no** service account, so none is needed). The connection verifies read access at once and create at the first make, and says so.

## 6. Idempotency, cancel, retry

- **One provider record.** `oauthFinish` already adds the record before the carrier spends the code and forgets it if the save fails; keep that. Cancel in W-G1 or a Deny leaves nothing. A second Connect for a provider that exists updates it (`ID` given), so a retry never makes a second record. The record is keyed by `(carrier, preset, project)`; adding a duplicate asks "You already have this project. Use it?".
- **One VM per make.** The VM name is chosen once in the sheet (`agents-1`) and `requestId` is a UUID made when **Make VM** is pressed and kept with the progress entry; Google treats a repeated `requestId` within 60 minutes as the same call: proved live, a second and a third insert (the third after the operation was `DONE`) returned the same operation id and made one VM. The id must be an RFC 4122 UUID (else 400 `idempotentRequestError`). A new `requestId` for a name that exists is a 409 `alreadyExists`. A retry after a crash first lists VMs by `label` and `name`: a found VM is adopted, not remade. A name clash with a foreign VM refuses with "A VM called agents-1 already exists" and suggests `agents-2`.
- **Partial failure.** Each step records what exists (ssh key, VM, disk). **Delete the VM** (also deletes the boot disk, `autoDelete`) is offered on any failed step after the insert. Quota errors (`QUOTA_EXCEEDED`, `ZONE_RESOURCE_POOL_EXHAUSTED`) say the zone and offer another zone without remaking the key.
- **Closing the sheet** leaves the set-up running (§3.3), as DigitalOcean.
- **Carrier gone.** The provider shows "its carrier is offline"; credentials do not move. Choosing another carrier is **Reconnect…** on that machine; the old carrier revokes nothing it cannot reach, and the card says to remove the app in Google if needed.

## 7. Carrier ownership and the browser-only path

Reusable credentials (refresh token, key, credential file) stay on the carrier (Principle 6). The control plane routes `oauthStart`/`oauthFinish` and the hand-back page at `oauth.agentloops.dev` (as DigitalOcean) and keeps neither verifier nor token. A web-only person needs one machine in their account to carry the provider: with none, the web page says "Add a machine first". A **hosted control plane with no machine** cannot guided-connect; `attached` on a carrier that is a Compute Engine VM is the zero-secret path, and `serviceAccountKey` stays as today. Browser-only OAuth works because the web page opens the consent page in a new tab and polls `oauthFinish`; the origin goes in `ProviderOAuthStart.origin` as for DigitalOcean.

Account and admin action are always shown: the card line is `alex@example.com · project my-agents-project · us-west1-b`; each refusal in §3.4 has the one-button fix of W-G3, and **Copy Message for Admin** produces plain text naming the project, the roles and the API.

## 8. Recovery

| Failure | Result |
| --- | --- |
| Carrier restarts mid-set-up | Progress rebuilt from labelled VMs; set-up continues at "Joining" |
| Refresh token revoked | `disconnected`; VMs keep running, Start/Stop fail with the §3.4 words |
| Secrets file lost | Names in the record without values read as `disconnected`; Reconnect restores |
| Control plane restored from backup | Records come back; credentials are still on carriers |
| VM address changes at Start | Handled since #1691 |

## 9. Verification (done on a real project, #9931)

Proved on 2026-12-25 and 2026-12-26 on the agents' project `agents-control` (us-west1-b) with a service account that had no roles, a test `e2-micro` VM and a test workload identity pool; all were deleted after. The bodies are on #7793.

| Item | Result |
| --- | --- |
| (1) consent with the two scopes, refresh, revoke | **Not proved.** Google refuses the agents' browser at sign-in ("This browser or app may not be secure", #9986), so the consent screen of an unverified client was not seen. Refresh and revoke are the standard OAuth calls, already used by `upload.py` on the same unverified client. Moved to #10600, blocked by #9986. |
| (2) `projects.list` with only `cloudplatformprojects.readonly` | **Works**: v1 `projects` and v3 `projects:search` answer 200 with that scope alone; with only `compute` they answer 403 `ACCESS_TOKEN_SCOPE_INSUFFICIENT`. Needs the Resource Manager API on in the consumer project (§5). |
| (3) error bodies for W-G3 | **Proved** for API off, IAM denied, scope missing, bad token and name clash (§3.4, §6). Billing off was **not** proved: it needs a project with Compute on and no billing account, and the agents have none to spare. The carrier keeps reading the words (`billing account`, `billing must be enabled`). |
| (4) `requestId` idempotency | **Works** (§6). |
| (5) attached identity | **Works**: the metadata server gives a `Bearer` token for one hour with the VM's scopes, and the account's email (§2). |
| (6) credential configuration file | **Works** through `golang.org/x/oauth2/google` (`ExternalAccount`): an OIDC provider with an uploaded JWKS, a `file` subject token, STS, then Compute; both direct federated access and `service_account_impersonation_url`. |

What the Mac build (#7800) may offer: the service account key, the attached identity and the credential configuration file as working paths; Google sign-in with the unverified-app warning (Alex's 2026-12-05 decision) once #9972 makes the real client and turns on the Resource Manager and Compute APIs in its project.

## 10. Plan (children of #7793, "blocked by" in order)

1. Task: Google flow in `provideroauth` + `credential` on the provider record + wire (`ProviderCredential`), run `scripts/wire.sh gen`. Blocked by Alex's approval of this model.
2. Task: Google OAuth client and verification (outside account; Alex's hands only for verification). Parallel with 1.
3. Task: carrier calls: projects, zones, machine types, `requestId`, adopt-by-label, port-22 check, price table.
4. Task: `attached` and `federation` credential sources.
5. Story: Mac Connect/Choose/Set up (W-G1…W-G4), docs, parity row. Then web.
