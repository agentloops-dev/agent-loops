---
diataxis: reference
devices: [mac, web, server]
description: The tools a machine provider offers - contract 1 - their arguments, their answers, the states, and how the control plane checks and calls them.
---

# Machine providers

A machine provider is an ordinary MCP server, over stdio, that the control plane uses to
start and stop the machines hosts run on. The one provider is the command provider that Agent
Loops ships, below; an MCP server of your own, with or without a tool map, is no longer a
provider (#6623). This page is the contract the command provider follows, version 1. The
control plane recognises it by its tool names and the version its list reports; it needs no
MCP extension.

The Mac adds every kind in Settings ▸ Machine Providers. The web page adds the API
presets (`digitalocean-api`, `codespaces-api`, `coder-api`, `aws-ec2-api`,
`gcp-compute-api`) in Settings ▸ Machine providers, because a person in a browser has no
shell where the control plane runs to sign a CLI in (#1808).

**From a repository (#1809).** `providers/create` takes `repository`, an https address. A
provider whose New Machine form has a `repository` property makes the machine from it,
given as owner/name (Codespaces). Any other gets the same request with no repository, and the
host clones it once it joins, before `clones`. The web page's New Machine sheet (Add a
Machine… ▸ a provider, or a provider's New Machine…) sends it when a person gives a
repository. The dedicated "Start a Machine from a Repository…" flow was removed (#7784).

## Tools

| Tool | Required | Takes | Answers |
| --- | --- | --- | --- |
| `workspaces_list` | yes | nothing | `{contract, workspaces: [Workspace]}` |
| `workspace_start` | yes | `{id}` | `{workspace: Workspace}` once it is running |
| `workspace_stop` | yes | `{id}` | `{workspace: Workspace}` once it is stopped |
| `workspace_options` | no | nothing | `{schema}`: the choices for a new machine, as JSON Schema |
| `workspace_create` | no | `{name, options, firstBoot?, rootBoot?}` | `{workspace: Workspace, firstBootRuns, rootBootRuns?}` |
| `workspace_delete` | no | `{id}` | `{}` once it is gone |

Contract 1 keeps these tool names and the `workspace`/`workspaces` payload fields; contract 2 may rename them.

### Making and deleting

- **`workspace_options`** answers a flat JSON Schema object: string, integer, boolean and
  `enum` properties, each with a `title`. The **New Machine** form is drawn from it. An
  `enum` property may have `x-costs`, its values' costs, such as
  `{"s-1vcpu-1gb": "$0.009/hour"}`, which the confirmation shows.
- **`workspace_create`** takes the name, the chosen `options`, and `firstBoot`: one shell
  line that installs Dragon Rider and joins it as a host, with a join code that works once. It
  ends with the new host's name as its second argument. Run it as the machine's own user on
  its first boot, never with sudo. Answer `firstBootRuns: true` if you will. Otherwise the
  person adds it over its `ssh`, as **Add as Machine…** does.
- **`rootBoot`** (optional, at most 16 KiB, #7154) is shell lines that run the person's own
  `root.sh` as root ([Set up new machines with your scripts](../how-to/set-up-machines-with-scripts.md)).
  Only the machine that carries the provider fills it in, from a `root.sh` that the person
  approved; no choice in the request sets it. Run it as root on the first boot, after the
  machine's user is made and before `firstBoot`, and let it run beside `firstBoot`: it starts
  in the background, and the first boot waits for it after `firstBoot`. It may call a shell
  function `agents_root_done` when the first boot defines one. Answer `rootBootRuns: true` if
  you will. A provider that does not declare it is not sent it, and the step says that it
  can't run root set-up. Which presets run it: [Set up new machines with your scripts](../how-to/set-up-machines-with-scripts.md#where-rootsh-runs).
- **`workspace_delete`** deletes the machine and everything on it. The control plane then
  removes its host, as **Remove** does.

Dragon Rider asks the person before it makes or deletes anything. The first-boot line is never
logged.

## A machine

| Field | Type | Meaning |
| --- | --- | --- |
| `id` | string | Stable across restarts, and unique in the list: a second machine with the same `id` is left out. What `workspace_start` and `workspace_stop` take. |
| `name` | string | Shown on the Providers page. |
| `state` | string | `running`, `starting`, `stopping`, `stopped` or `unknown`. Anything else is read as `unknown`. |
| `ssh` | string, optional | How the control plane's machine reaches it: `user@host`, an alias in its ssh config, or `user@host -p 2222`. It may change between starts, as a VM's address can: the tunnel and the ssh start use the one listed now, and check the host key trusted at the install (#1691). |
| `tunnel` | boolean, optional | It can't reach the control plane, so the control plane holds a reverse tunnel over ssh. |
| `hostKeyRenews` | boolean, optional | Its ssh host key is made again at each start, as a Google Cloud workstation's is. After a Start that the control plane made, its ssh start takes the key it is offered and pins it again; at any other time a changed key is refused (#1701). |
| `cost` | string, optional | Shown as it is, such as `$0.03/hour while running`. At most 120 characters. |
| `price` | object, optional | Its list price, which the control plane banks as compute spend each hour (#5525): `{amount, currency, per, while}`. `amount` is a number above 0, `currency` an ISO 4217 code such as `USD`, `per` is `hour` or `month` (a month is 730 hours), and `while` is `exists` (billed also when off, as a droplet is) or `running`. A price with any part missing or wrong is left out whole. The `digitalocean-api` preset reads `size.price_hourly` from the droplet list: per hour, while it exists. It is the list rate, not the invoice: caps, discounts and other charges are not in it. |
| `idleTimeoutMinutes` | integer, optional | The provider stops it by itself after this many minutes with no use, as GitHub stops a codespace. The `codespaces-api` preset reads it from GitHub's `idle_timeout_minutes`; a command provider's `json` paths can name it too. The machine's page says *Kept awake while it works; GitHub stops it N minutes after that.* (#4803) |

## Answers and failures

- **Answers.** A tool answers in `structuredContent`. A server that can't may put the same
  JSON in its first `text` content.
- **Failures.** A failure is a result with `isError: true`. Its text is shown to the person
  as it is, in the provider's words, cut at 1 KB, so write a sentence.
- **Repeats.** A start of a running machine succeeds at once, and so does a stop of a
  stopped one.

## How the control plane uses it

- **Checks.** When a provider is added, its `tools/list` must have the three required
  tools. Its first `workspaces_list` must report `contract: 1` or `contract: 2` (contract 2
  adds `price`; a contract 1 list may carry it too, and an older control plane leaves it
  out, so the command provider still says 1). If either fails, the
  provider is refused, naming what is missing.
- **Lists.** The control plane lists each provider when it starts, every five minutes,
  after every start and stop, and when the Providers page opens.
- **Time limits.** A list gives up after 30 seconds. A start or stop gives up after ten
  minutes, and the person is told so.
- **One at a time.** Starts and stops go one at a time per machine. A second **Start**
  while one is under way joins it.
- **Connecting.** After a successful start, the control plane waits for the host's agentsd
  to connect. After two minutes it starts agentsd over the machine's `ssh`, without
  installing anything. After ten minutes it gives up.
- **Linking what it made.** A machine made with `firstBootRuns` is linked to its host
  when a host of its name joins, within ten minutes.
- **Where it runs.** The control plane keeps each provider's record and runs its lists,
  starts and stops, timers and wake-ups, but the provider's server runs on the machine that
  carries it (`machine` in its record, #3398). Each call goes to that machine on its uplink's
  channel 0, which only the control plane writes, as `providers/carry`; the machine runs the
  server and answers. A provider whose machine is offline can't be called until it is back.
  A control plane with several copies doesn't run providers yet.

## Secrets

- **Where they live.** On the machine that carries the provider, in
  `~/.agents-secrets/provider-secrets.json`, readable by its user only (#3398). The control
  plane passes the values an add or an update is given on to that machine once, as
  `providers/keepSecrets`, and keeps only their names. `providers/forget` deletes them when
  the provider is removed. They are not in the store, a store copy, a handover or a backup.
- **How the provider gets them.** The machine fills them in: the command provider gets them as
  environment variables. What it answers goes back with each value said as `${NAME}`.
- **A codespace over ssh.** The machine that carries a codespaces provider starts a
  codespace's agentsd over ssh with `gh` and the token (`providers/ssh`), reads its host
  key for a link, and installs Dragon Rider in it for Add as Machine… (op `install`, #3497).
  `machines/install` names the provider and the workspace; the control plane makes a host code
  for the caller, who must own the carrying machine, and sends it with the trusted key's
  fingerprint. That machine checks the host key, then runs
  `curl … <url>/v1/install.sh | sh -s -- '<code>' '<name>'` in the codespace, with the
  address and pin the code names, and says each step back as `machine/installProgress`, which
  clients hear as `control/installProgress`. This works on a hosted control plane too: the
  ssh is the carrying machine's. The control plane has no token, so it keeps no tunnel to a
  codespace: the codespace dials the control plane's own address, which must be one it can
  reach.

## The command provider

The command provider, `machine-commands`, ships with the control plane. It is a provider
that runs command lines you give it, or a preset's, through the shell. It follows the
contract on this page and speaks stdio. Its whole configuration is the JSON in
`WORKSPACE_COMMANDS_CONFIG`. Its secrets are the other environment variables the control
plane passes it, which its commands can use as `$NAME`.

```sh
WORKSPACE_COMMANDS_CONFIG='{"preset":"docker","containers":["devbox"],"ssh":"dev@127.0.0.1 -p 2222"}' machine-commands
```

### Machines, written out

```json
{
  "machines": [
    {
      "id": "devstack-1",
      "name": "devstack",
      "start": "cws start devstack-1",
      "stop": "cws stop devstack-1",
      "status": "cws status devstack-1",
      "ssh": "devstack-1.cws",
      "tunnel": false
    }
  ]
}
```

- `id` defaults to `name`.
- `${…}` with no value of its own (`${TOKEN}`) is left for the shell, so a secret in the
  environment can be used either way.
- `status` is optional. Without it, the state is the last start's or stop's result while the
  server runs, and `unknown` before that.

#### Many machines from one entry

```json
{
  "list": "doctl compute droplet list --tag-name agents --format ID,Name,Status,PublicIPv4 --no-header",
  "columns": ["id", "name", "state", "ip"],
  "start": "doctl compute droplet-action power-on ${id} --wait",
  "stop": "doctl compute droplet-action power-off ${id} --wait",
  "ssh": "root@${ip}",
  "states": { "active": "running", "off": "stopped", "new": "starting" },
  "create": "…", "delete": "…"
}
```

- `list` prints one machine per line, split on whitespace into `columns`. The last column
  takes the rest of the line.
- Or, instead of `columns`, `"json": {"items": "<path to the array>", "id": "<path>", "name":
  "<path>", "state": "<path>", …}` reads the output as JSON. A path is dotted keys, with
  `[0]` for an item of a list, within each item. An empty `items` means the output is the array.
- `${column}` in a template is the value from the machine's row. It is shell-quoted before
  the command runs.
- `create`, `delete` and `options` need `list`, which finds what `create` made by its
  name. `create` fills in `${name}`, `${firstBoot}`, `${rootBoot}` and each option's key (an
  option named `firstBoot` or `rootBoot` fills in nothing); with `${firstBoot}` it answers
  `firstBootRuns: true`, and with `${rootBoot}`, `rootBootRuns: true`. In a command,
  `${rootBoot}` is the path of a file that holds the lines, readable only by the control
  plane's user and removed after the create (#7159), because the lines can be too long for a
  command line, and a command line shows in `ps`; it is empty when there is no `root.sh`.
  Start the lines as root on the machine, detached: a create has a limit of 10 minutes too.
  For example, `scp ${rootBoot} root@${name}:/tmp/r.sh && ssh root@${name} 'nohup sh /tmp/r.sh >/dev/null 2>&1 &'`.
  In a `create` request, `${rootBoot}` is the lines themselves, as for user data. `delete` fills in `${id}` and the machine's columns.
  `options` is the New Machine form's JSON Schema; a property's `default` fills in a
  choice left out.
  Of the presets, `docker` with an `image` and `digitalocean-api` have them.
- `states` maps the CLI's words to contract states. A status output is matched
  case-insensitively after trimming whitespace.
- A path may pick an item of a list by a key's value: `networks.v4[type=public].ip_address`.
  `[]` takes the rest of the path in each item and joins the lists it finds:
  `reservationSet[].instancesSet`.

#### A web request in place of a command (#1119)

`list`, `start`, `stop`, `create` and `delete` may each be a request in place of a command:

```json
{
  "list": { "url": "https://cws.example/v1/machines", "headers": { "X-Api-Key": "${CWS_KEY}" } },
  "json": { "items": "machines", "id": "id", "state": "status" },
  "start": { "method": "POST", "url": "https://cws.example/v1/machines/${id}/start",
             "headers": { "X-Api-Key": "${CWS_KEY}" } },
  "stop": { "method": "POST", "url": "https://cws.example/v1/machines/${id}/stop",
            "headers": { "X-Api-Key": "${CWS_KEY}" }, "body": { "force": false } }
}
```

- `method` defaults to `GET`. `url` must be `https://` (or `http://`).
- `${…}` in `url` and in `body`'s text takes the machine's values. Each value in `url` is
  escaped as one path segment or query value.
- Only `headers` take a secret: `${NAME}` that is not a value is the provider's secret of that
  name. A secret is never put in an address, a log or an error. A secret that is not given
  fails the call with "It needs the NAME secret."
- A list request's answer is read as JSON: it needs `json`, not `columns`. With
  `"answer": "xml"` it is read as XML, into the same values: an element with children is an
  object, a list (children all `<item>`, or a name ending in `Set`) an array, and anything else
  its text. A refusal's words come from `Errors.Error.Message`, as AWS gives them.
- `"awsSign": {"service": "ec2", "region": "us-east-1"}` signs the request with AWS's
  Signature Version 4 from the secrets `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY` (and
  `AWS_SESSION_TOKEN` when given). The secret key is never sent.
- `"googleAuth": {"scope": "https://www.googleapis.com/auth/compute"}` sends the request with an
  OAuth access token for the scope, which the service account's JSON key in the secret
  `GOOGLE_SERVICE_ACCOUNT_KEY` gets from its `token_uri` with a signed JWT (RFC 7523). The
  token is kept until a minute before it ends. The key is never sent, logged or said.
- An answer other than 2xx is a failure, in the provider's own words (its JSON's `message`),
  cut at 1 KB. A redirect is not followed, so a header never goes to another address.

### Presets

`{"preset": "<name>", …parameters}`. A preset is a set of the commands above, compiled in.
Its parameters fill them in.

| Preset | Parameters | List / start / stop | ssh |
|---|---|---|---|
| `docker` | `containers` (names, optional), `ssh`, `image` (optional) | With `containers`: `docker inspect -f '{{.State.Status}}' ${id}` / `docker start ${id}` / `docker stop ${id}`. Without: `docker ps -a --filter label=agents.machine --format '{{.Names}}\t{{.State}}\t{{.Label "agents.ssh"}}'`, columns `id state ssh`, with the same start and stop. A container opts in with `docker run --label agents.machine --label agents.ssh='…'`. With `image` and no `containers`: create `docker run -d --name ${name} --label agents.machine ${image}`, then, with a `root.sh`, `docker cp ${rootBoot} ${name}:/tmp/agents-root-boot.sh && docker exec -d -u root ${name} sh /tmp/agents-root-boot.sh` (detached, #7159), then `docker exec ${name} sh -c ${firstBoot}`, delete `docker rm -f -v ${id}`, options `image` (default the given one). States: running→running, exited/created→stopped, restarting→starting. | each container's `agents.ssh` label; else `ssh` as given |
| `doctl` | `tag` | `doctl compute droplet list --tag-name ${tag} …` / `droplet-action power-on --wait` / `power-off --wait`. States: active/new/off. | `root@${ip}` or `user` param |
| `codespaces` | `repo` (optional) | `gh codespace list --json name,displayName,state` / `gh codespace ssh -c ${id} -- true` (a codespace starts when used) / `gh codespace stop -c ${id}`. States: Available→running, Shutdown→stopped, Starting→starting. | `gh codespace ssh --config` alias, `tunnel: true` |
| `coder` | none | `coder list -o json` / `coder start -y ${id}` / `coder stop -y ${id}`. Read as JSON (`latest_build.status`). | `coder.${name}` (from `coder config-ssh`) |
| `gcloud-workstations` | `cluster`, `config`, `region`, `project` (optional: gcloud's default), `ssh` | `gcloud workstations list … --format='value(name.basename(),state)'` / `start` / `stop`. States: RUNNING (STATE_RUNNING in older gcloud) and so on; RECONCILING→starting. A workstation's ssh host key is new at each start: the ssh start after a Start takes the new one (#1701). | `ssh` as given (an ssh config host that reaches `gcloud workstations start-tcp-tunnel`), `tunnel: true`, `hostKeyRenews: true` |
| `digitalocean-api` | `tag`, `user` (default `root`), `sshKeys` (optional, key ids or fingerprints), `tunnel`, `api` (optional) | Secret `DIGITALOCEAN_API_TOKEN`. `GET /v2/droplets?per_page=200&tag_name=${tag}` / `POST /v2/droplets/${id}/actions` `{"type":"power_on"}` / `power_off`. Create `POST /v2/droplets` with the tag and `user_data` that makes the user `agents`, starts `${rootBoot}` as root beside the install, runs `${firstBoot}` as `agents`, with linger, and restarts the user's manager when `root.sh` gave the user a group; options `region` (`nyc3`), `size` (`s-1vcpu-1gb`), `image` (`ubuntu-24-04-x64`). Delete `DELETE /v2/droplets/${id}`. States as `doctl`. | `${user}@` the public IPv4 |
| `codespaces-api` | `repo` (optional, owner/name), `ssh` (optional), `api` (optional) | Secret `GITHUB_TOKEN`. `GET /user/codespaces` (or `/repos/${repo}/codespaces`) / `POST /user/codespaces/${id}/start` / `…/stop`. States as `codespaces`, and Queued, Awaiting, Rebuilding→starting. Makes a codespace from a repository (#1809): `POST /repos/${repository.owner}/${repository.name}/codespaces` with the name as `display_name`, the form's options `repository` (owner/name, optional: with none, `github/codespaces-blank`, #4260, a classic token only), `machine` and `idleTimeout`; delete is `DELETE /user/codespaces/${id}`. The form is read from the account (#9740): with a GitHub App user token (`ghu_`), the repositories of the App's installations (`GET /user/installations`, then each one's repositories; none: `not_installed` with the install page), else `GET /user/repos`; and for the first, who pays and the machine types (`codespaces/new`, `codespaces/machines`). The tools `codespaces_repositories` (100 a page, at most 1000) and `codespaces_repository` (payer, location, machines, GitHub's refusal) read the same. GitHub's create has no idempotency key, so the list is read before each try and a codespace with the new one's display name is adopted, not made again; a 202 is the codespace GitHub retries, never sent again; a refusal is GitHub's message with its status. It has no user data, so `firstBootRuns` is false: Add as Machine… installs Dragon Rider over ssh. | `cs.${id}.${branch}` (gh's `--config` host, ProxyCommand gh) or `ssh`; `tunnel: true` |
| `aws-ec2-api` | `region` (such as `us-east-1`), `tag` (a tag key, default `agents`), `user` (default `ec2-user`), `tunnel`, `api` (optional) | Secrets `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY` (and `AWS_SESSION_TOKEN` for a role's keys); each request is signed with SigV4. EC2's Query API, answered in XML: `DescribeInstances` with the tag and every state but terminated, read at `reservationSet[].instancesSet` / `StartInstances` / `StopInstances` with `InstanceId.1=${id}`. Name from the `Name` tag. States: pending→starting, running, stopping and shutting-down→stopping, stopped. No create or delete. | `${user}@` the public IPv4 |
| `gcp-compute-api` | `project`, `zone` (such as `us-west1-b`), `label` (a label key; the control plane gives a new provider `agents-<its id>` (#9932), and one kept before has `agents`), `user` (default `agents`), `sshKeys` (optional, public key lines), `tunnel`, `api` (optional), `credential` (`serviceAccountKey`, the default, `attached`, `oauth` or `federation`), `metadata` (optional, with `attached` and `api`, for a test), `sts` (optional, with `federation` and `api`, for a test) | Secret `GOOGLE_SERVICE_ACCOUNT_KEY` (`googleAuth`), or with `credential` `attached` (#9932) no secret: the token of the service account attached to the Compute Engine VM that carries it, from its metadata server. With `oauth` (#9935), a Google sign-in through `providers/oauthStart` (with `commands`: `project`, `zone`) and `providers/oauthFinish`: scopes `compute`, `cloudplatformprojects.readonly`, `openid email` (never `cloud-platform`), offline with consent; the carrier keeps `GOOGLE_OAUTH_ACCESS_TOKEN`, `GOOGLE_OAUTH_REFRESH_TOKEN`, `GOOGLE_OAUTH_EXPIRES_AT` and `GOOGLE_OAUTH_SCOPE`, refreshes the access token before a call, and revokes the grant when the provider is removed. The OAuth client is a build value (`AGENTS_GOOGLE_OAUTH_CLIENT_ID`, `AGENTS_GOOGLE_OAUTH_CLIENT_SECRET`); a build with none says so in `providers/discover`. With `federation` (#9935), secret `GOOGLE_CREDENTIAL_CONFIG`: a workload identity federation `external_account` file, used by Google's own flow (`golang.org/x/oauth2/google`) for short tokens from STS, with impersonation when the file names a service account; the file must send its subject token only to `sts.googleapis.com` and `iamcredentials.googleapis.com`, and must not name an `executable` source. `providers/discover` says whether the carrier has an attached identity and a Google client. One provider for each carrier and project; `ProviderSummary.credential` gives the method, the account and the state (`connected`, `disconnected`, `scope_missing`, `api_disabled`, `permission_denied`, `billing_disabled`). `GET /compute/v1/projects/${project}/aggregated/instances?filter=labels.${label}:*` (every zone's, #9933) / `POST …/zones/<the VM's zone>/instances/${id}/start` / `…/stop`. Create `POST …/zones/${zone}/instances?requestId=<UUID>` (#9933: the requestId is kept for the name and zone, at most 20 for an hour, so a retry is the same insert; a labelled VM of the name is adopted; a foreign one is refused with another name to choose; `QUOTA_EXCEEDED` and `ZONE_RESOURCE_POOL_EXHAUSTED`, also from the operation, which the make waits on for a short time, say to choose another zone) with the label, the network tag `agents-ssh`, a boot disk that is deleted with the VM, an external address on the `default` network, the keys in the metadata `agents-ssh-keys`, and a startup script that runs each first boot once (its hash is the metadata `agents-first-boot-id`, never the command; #9934): it makes the user `agents` with those keys (not Google's `ssh-keys`, whose user is a sudoer), turns on linger, starts `${rootBoot}` as root beside the install, runs `${firstBoot}` as `agents`, and restarts the user's manager when `root.sh` gave the user a group; options `zone` (the provider's), `machineType` (`e2-standard-2`), `image` (`projects/debian-cloud/global/images/family/debian-12`), `diskSizeGb` (`20`); read from the project (#9933), `zone` is an enum of its zones that are up, the provider's first and the rest nearest first, and `machineType` an enum of 12 recommended types with `x-titles`, `x-sizes` (vCPUs, memory, zones) and `x-costs` (about $N/month from a table shipped with the build, us-central1 on demand; other types show none). Tools `gcp_projects` (one page of 50 of the active projects, at most 200, from the Resource Manager with `cloudplatformprojects.readonly`) and `gcp_check` (the project's state, with the action, the page and a message for an admin); a client reads both with `providers/discover` `provider` and `read` (`projects`, with a `cursor` bound to the person and the provider for 10 minutes, or `check`; providers.google/3, #10602), which the carrier answers as `providers/carry` calls `gcp_projects` and `gcp_check` (providers.carry/15); and `gcp_setup` (#9934, `providers/carry` call `gcp_setup` with providers.carry/14): a VM's set-up now from Compute Engine (`asked`, `starting`, `running`, `stopped` or `gone`) and, once it runs, the port 22 check, a TCP connect from the carrier to its external address: `open`; `checking` while it boots (a refused connect, or no answer in the first 90 s after RUNNING); `closed` after that, with "Port 22 is closed on network ‘default’" and the admin's command `gcloud compute firewall-rules create agents-ssh --project <project> --network <network> --allow tcp:22 --target-tags agents-ssh` (Agent Loops makes no firewall rule); `no_address`. The carrier keeps the progress of the VMs it makes, at most 20, each 24 hours after it ended, and makes a lost entry again from the labelled VM (`rebuilt`). The control plane asks once the VM is listed running, while Join machine waits: a closed port is a warning on Create machine, with the command, and the set-up goes on (the host joins outward). Re-run on the same VM is `providers/create` with the same name: a make that adopts a labelled VM with a new first boot puts the new startup script on it (`setMetadata`, its other items kept) and restarts it (reset, start or resume); the same first boot only adopts it. Delete the VM after a failed step is `providers/deleteWorkspace`. Delete `DELETE …/instances/${id}`. States: PROVISIONING and STAGING→starting, RUNNING, STOPPING and SUSPENDING→stopping, TERMINATED, STOPPED and SUSPENDED→stopped. | `${user}@` the external IPv4 |
| `coder-api` | `url` (the deployment) | Secret `CODER_SESSION_TOKEN`. `GET /api/v2/machines?q=owner:me` / `POST /api/v2/machines/${id}/builds` `{"transition":"start"}` / `stop`. States as `coder`. | `coder.${name}` (from `coder config-ssh`, ProxyCommand coder) |

A CLI preset needs its CLI installed and signed in where the control plane runs. If the CLI
isn't there, its first command exits 127, and the error is "‹cli› isn't installed where the
control plane runs". An API preset (`-api`) needs only its token, as the provider's secret.
`api` sends it somewhere other than the provider's own address (a proxy); the API presets'
tests point it at a fake server.

### Behaviour

- Commands run through `/bin/sh -c`, from the server's working
  directory (the control home).
- Timeouts: `status` and `list` 25 s; `start`, `stop`, `create` and `delete` 9 min 55 s.
- A non-zero exit is a failure. The text is the last 20 lines of stderr (or stdout), cut at
  1 KB.
- `workspace_start` runs `start`, then `status` if there is one, until it says running, every
  5 s within the timeout. `workspace_stop` does the same for stopped.
- No command runs as root, and nothing asks for sudo. A preset never adds `sudo`.
- It writes nothing to disk and logs to stderr. Commands are logged, but the environment is
  not, and neither are `${…}` values that come from secrets.
- `machine-commands --version` prints its version.

## Related

- [Start machines from Dragon Rider](../how-to/start-machines-from-agents.md)
- [Add a machine provider](../how-to/add-a-machine-provider.md)
