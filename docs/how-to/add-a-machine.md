---
diataxis: how-to
devices: [mac, server]
description: Add a Linux server, or another Mac, to your control plane as a host, so every window and phone sees its folders.
---

# Add a machine

A server is a Linux machine that runs agents for you. Once it is a host of your control
plane, a folder can live on it: its agents run there, on its files, and keep working when
your Mac is asleep or closed. Every paired window, iPhone and iPad sees it within seconds,
with nothing to do on each.

A server joins by connecting out to the control plane over HTTPS, so nothing has to reach
it and no port needs opening. See [Folders, hosts and worktrees](../explanation/folders-machines-worktrees.md).

## Before you start

- A window paired with your control plane. See
  [Set up Dragon Rider on this Mac](set-up-on-this-mac.md).
- A Linux machine on x86-64 or ARM64. This guide calls it `devbox.example.com`.
- The server can reach the control plane's address over HTTPS. If the control plane runs
  on your Mac, that means the server is on the same network as the Mac and can resolve its
  `.local` name.
- `curl` on the server, and its CA certificates if the control plane has a publicly
  trusted certificate.
- For installing over ssh instead of running a command yourself: a server you can
  `ssh` to from Terminal on this Mac, by a name in `~/.ssh/config` or as `user@host[:port]`.
  The control plane makes the ssh connection with your config, agent and keys, so it must
  be able to reach the server. A control plane on another machine needs a private key.
- Runtimes on the server, installed and signed in there as the user your agents run as.
  See [Runtimes](../reference/runtimes.md).

## Steps

### Run a command on the server

1. In the window's sidebar, open the **Machines** header's menu and choose
   **Register a Machine…** (on the web page, **Add a Machine…**). With **Run a command** chosen, the sheet shows one command,
   which works once.
3. Click **Copy**.
4. On the server, as the user your agents should run as, paste the command into a shell
   and run it.

   It downloads the host into `~/.agents-server`, checks it, starts it, and says
   **devbox joined the control plane.** Where the server has a systemd user session, the
   host runs as the user service `agents-host`; to keep it running after you log out, run
   the `loginctl enable-linger` line it prints.

   The sheet says **devbox joined.** and lists the git repositories it found on the server,
   unticked (see [Choose its folders](#choose-its-folders)). The server is listed under
   **Machines** in the sidebar, and has a heading of its own in the folders list.

The host then installs each runtime that is working on this Mac or that you have
an account for on one of your online machines, into `~/.agents-server/tools`,
from the pins the control plane gives with the host (#1312). A runtime that is
out of allowance, or that still needs a sign-in, is included. One install serves
each runtime, however many accounts it has. Setup then asks you to sign in on the
new machine. When no online Mac answers, the default is Claude and Codex, and the
host adds each other runtime you have an account for. This takes about a minute and 500 MB
for Claude. Until it is done, **Runtimes** says each one is installing. You can
still install another runtime later with **Install** under **Runtimes**. The
server needs glibc 2.28 or later. Alpine (musl) can't run them.

### Sign Grok in during machine setup

When machine setup reaches **Sign-in**, the Mac window shows a Grok device-code card if Grok
needs an account sign-in. Open its link, sign in with an existing Grok Build subscription
account, type the code on that page, then click **Done** on the card. The sign-in stays on
that machine. This setup flow does not read `XAI_API_KEY` or use an API key.

### Sign OpenCode in during machine setup

When **Sign-in** asks for OpenCode, the step shows OpenCode's link and one-time code, as it
does for Codex. Open the link in any browser, sign in with an existing ChatGPT Plus or Pro
account, enter the code, then click **Done**. Setup does not use an API key.

A remote machine that installs OpenCode after setup, for example when its first OpenCode
session starts, asks the same way: the session shows a sign-in card with the link and the
code, and what you sent waits until OpenCode is signed in (#8414). Until then, OpenCode
offers only its own models.

To sign in from a terminal instead, run the command shown in that step on the
new machine. The command uses the installed OpenCode and the same data directory as Dragon Rider.
Choose **OpenAI**, then **ChatGPT Pro/Plus (headless)**. Open the link that OpenCode shows,
sign in with an existing ChatGPT Plus or Pro account, and enter the one-time code.

When setup detects the sign-in, choose an OpenAI model when you start an OpenCode session.
The sign-in stays on that machine. See [OpenCode's ChatGPT sign-in guide](https://opencode.ai/docs/providers/#chatgpt).

### Set the machine up with one command

`agentsd install --join '<host code>'` is the one installer. Run it on the machine, by hand or through any channel that reaches it (ssh, `docker exec`, `gh codespace ssh`). It does steps 3 to 6 and step 8 of a machine's set-up, and says each step to the control plane as it ends, so the machine's page shows them:

1. **Install Agents:** puts this host in `~/.agents-server`, starts it (a systemd user service where there is systemd, else in the background) and waits until it has joined.
2. **Compare digits:** the host joined with a code the control plane made for it.
3. **Install runtimes** (each runtime that is working on this Mac or that you have an account for, or each `--runtime <id>`) and **send projects**, at the same time. A remote machine installs only those runtimes, and every one of them, including one that is out of allowance or still needs a sign-in. One install serves each runtime, however many accounts it has. Setup then asks you to sign in on the new machine. A named `--runtime` list is installed as given. When no online Mac answers, the default is Claude and Codex, and the remote machine adds each other runtime you have an account for. For each `--project <folder>` on the machine, a script `.agents/setup.sh` in the project runs with `bash -e`, as the machine's user, in the folder, with `AGENTS_SETUP=1`, `AGENTS_PROJECT`, `AGENTS_MACHINE` and `AGENTS_FROM_POOL` (`1` with `--from-pool`) and no credentials, for up to 10 minutes. Its exit code is the result, and its last lines are shown when it fails. Write it so that it is safe to run again. Put its own checks (`command -v node`, a version) at its end, so that a check that fails makes the run fail. A failure is for that project only: the machine is still ready for others. One script runs at a time on a machine. See [the project’s set-up script](set-up-machines-with-scripts.md#the-projects-set-up-script) for when it runs after a session transfer.
4. **Smoke session** (step 8): Auto selects an eligible runtime on this machine at the Fast model level. If the runtime runs out of allowance, Auto starts the same check on another eligible runtime. The step passes when a runtime answers and finishes its turn. It shows the time to the first word and reports the cause of a failure within two minutes. It runs in the first project or, if there is no project, in a scratch project that setup removes at the end. Setup archives each session. `--no-smoke` omits this step.

`--no-runtimes` is for a machine whose environment runs no sessions, such as a machine group's staging or production member (#8086). The machine joins and starts its host, and installs no runtime, toolset or MCP server; it has no sign-in or smoke step. `install.sh` takes it too (`sh -s -- --no-runtimes '<host code>'`). The control plane adds it by itself when it installs on a group member whose environment the organisation's **Session environments** leaves out.

After the machine joins, select **Try Again** on its page to start from the first failed step.
The machine runs the remaining steps when it connects to the control plane. A smoke session
that passed stays passed. For **Root set-up**, the machine reads the result of root.sh again.
The installer also works in a Docker container.

### Or add it over ssh

1. In the sidebar's **Machines** menu, choose **Register a Machine…**, then choose
   **Over ssh**.
2. In **Server**, type the server. The box offers the hosts in your `~/.ssh/config`, each with
   the `user@host` ssh resolves it to; choose one, or type any `user@host`,
   `user@host:port` or `ssh://user@host:port`. Under the box, the sheet says what ssh makes of
   it, such as **ssh reaches it as agents@devbox.example.com:2222.**
3. Give it a **Name**, or leave the one guessed from the server.
4. Leave **Key** empty to log in as `ssh` does from Terminal, or click **Choose…** to use one
   key for this install only.
5. Click **Install**.

   If the server's key is already in your `known_hosts`, the install goes straight on. If it
   isn't, the sheet says **This server's key isn't in your known_hosts. Its key is:** and a
   fingerprint. Check it matches the server: on the server,
   `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub` prints it. Click **Trust and
   Install**. The key is trusted for this install and the server's tunnel; your
   `known_hosts` is not changed. If the key has **changed** since your `known_hosts` saw it,
   nothing is installed: remove the old key with `ssh-keygen -R` if the server was rebuilt,
   and try again.

   The sheet ticks through **Checking the system…** and **Installing Dragon Rider…**, then says
   **devbox joined.**

The key is read once, for this install. The control plane keeps neither the key nor the ssh
connection, and afterwards the server connects out by itself like any other.

#### A server that can't reach this Mac: use an ssh tunnel

A server your `~/.ssh/config` reaches through a `ProxyJump` or `ProxyCommand`, such as a
cloud workspace behind a bastion, usually cannot dial back to this Mac. For such a server,
**Use an ssh tunnel** is on by default. Turn it on for any other server that can't reach this
Mac, or off for one behind a bastion that can. Once you set it, the sheet leaves it as you set
it. Only a control plane on this Mac can hold a tunnel.

With a tunnel, the control plane keeps an ssh session open to the server, logging in as `ssh`
does for you from Terminal. That session forwards port 8791 on the server's loopback back to
the control plane, and nothing else: any `LocalForward`, `RemoteForward` or `DynamicForward` in
your config is not opened on it. The server's host dials `https://127.0.0.1:8791`, and the
certificate is still checked by its pin. The key, if you chose one, is still read only for the
install.

If the server won't open that port (something else has it, or its sshd has
`AllowTcpForwarding no`), or the session drops, the server goes offline. Under **Machines** its
line says **ssh tunnel down** and ssh's reason. The control plane starts the session again by
itself, waiting longer each time it fails, and at once when this Mac wakes or its network
changes. When you remove the server, the tunnel closes.

What the control plane passes to ssh, and how each common `~/.ssh/config` option fares, is in
[ssh options](../reference/ssh-options.md).

### Run Your set-up

Put your user set-up in `~/.agents/machine-setup/setup.sh` on the machine that carries your provider.
Turn on **Machine scripts** in Settings ▸ This app ▸ Features. When you make a machine, review and
approve new or changed script text. The machine runs the approved script as your user before
**Pull projects**. **Root set-up** runs `root.sh` separately, as root.

The control plane keeps the approved `setup.sh` for delivery when the sender is offline. If the
new machine still needs to join your lock, **Your set-up** shows that it is waiting. Keep a device
that can sign online. If the script fails, the checklist shows the failure and holds **Pull projects**
until the script succeeds. A warm pool can pull its saved projects before you claim a machine.

Use **Run Again** to run the installed copy. On the machine page, use **Send Set-up…** and
**Approve and Send** to approve new text for that machine. A manually joined machine can also
get its first script from that control. Write the script so it is safe to run again. It runs in
the user's home folder with `bash -e`, `AGENTS_SETUP=1`, `AGENTS_MACHINE` and `AGENTS_FROM_POOL`,
for up to 10 minutes. Keep tokens in Secrets.

#### Secrets in setup.sh

To use a secret, name it in a `# secrets:` line in the comments at the top of the script, at most 20 names:

```bash
#!/bin/bash
# secrets: GH_TOKEN NPM_TOKEN
gh auth login --with-token <<<"$(agents-secret GH_TOKEN)"
```

- The run gets `agents-secret` on its `PATH`. It gives only the names that the script declares, and only while the run goes on. Each read is recorded, with the place `setup.sh` and the script's hash.
- A new machine has no copy of your secrets until one of your apps seals one for it. Until then the step waits as **Needs you** and says *Open Dragon Rider to send GH_TOKEN to this machine.* After 24 hours, the step fails with the same message. **Try Again** starts a new wait. The script has a separate 10-minute limit.
- A declared secret that is not one of yours, or that has **Ask before use**, fails the step before the script runs, and the step names it. Nothing asks while the script runs.
- A project's `.agents/setup.sh` gets no secrets.
- A tool that writes a token to its own file (`gh auth login`, `npm login`, `~/.netrc`) leaves it there, and every agent on that machine can read that file.

### Choose its folders

Nothing on the server becomes a folder by itself (#656). Once it joins, Add a Machine lists each
git repository directly inside the paths under **Auto-detect** (`~`, `~/src` and the like, `~`
being the server's home), each unticked, and the same list opens later from **Choose
Folders…** on the server's row under **Machines**, or on **This Mac**'s.

1. Tick the repositories to add. One that is already a folder is shown ticked and greyed.
2. To add a folder that is not listed, type its path on the server, such as `~/work/app`, and
   click **Add Folder**. It joins the list, ticked.
3. Click **Add N Folders**, or **Skip** to add none.

With **Suggest folders on a host** off, nothing is listed and only the folder box is there.

### Put a folder on it

1. Choose **File ▸ Add Folder On** or **File ▸ Clone Folder On**, then the server's
   name.
2. For a folder, choose one on the server, then click **Add as folder**. A clone goes
   into your home folder on the server.

   The folder appears under the server's heading. Start agents in it the usual way; the
   runtime menu offers the runtimes on the server.

### Sign Claude, Codex or Grok in on the server from the web page

Sign Claude, Codex or Grok in on each server. The web page opens the sign-in page in your
browser. When an agent on a server needs to sign in, a question card gives you the link and code.

1. On the web page, open **Machines ▸ Runtimes**. Under the server's heading, Claude, Codex
   or Grok says **Not usable: not signed in**. Click **Sign In…**.
2. Click the link, and sign in to your account on the page it opens. (The copy icon next
   to it copies the link.)
   - **Claude:** the page gives a code. Copy it, click the paste icon next to the code field, and
     click **Sign In**. You cannot type in the field.
     Claude makes a sign-in that lasts a year, kept on the server for Dragon Rider only.
   - **Codex:** type the code the sheet shows on the page, then click **Done**. If OpenAI
     does not take the code, turn on device code sign-in in ChatGPT's security settings.
   - **Grok:** type the code the sheet shows on the page, then click **Done**. Sign in with
     an existing Grok Build subscription account. Grok keeps that sign-in on the server, in
     `~/.grok/auth.json`.
3. Or, for Claude or Codex, click **Use an API Key Instead**, and paste an Anthropic or OpenAI
   API key. For Claude, a token that `claude setup-token` made on another computer works too.
   Grok's sheet has no API key, and machine setup does not read an xAI key from Secrets.

The row then says **Signed in on this machine**. If the sign-in ends, use **Sign in again**.

### Git access on the server

A private repository needs git access on the server itself: a credential helper of its own,
or ssh agent forwarding. The server does not use this Mac's git access.

### Add another Mac

A second Mac joins with a Mac code from Pair a Client…. Its window pairs and its host joins in one step.

1. In the window on the first Mac, open **Settings ▸ Clients**, click **Pair a Client…**, choose **Mac**, and
   copy the code.
2. On the other Mac, install and open Dragon Rider. Open **Settings ▸ Control plane**, click
   **Connect to Another…**, then **Use a Code…**. Paste the code, click **Next**, and then
   **Connect**.

   The other Mac runs its agents for the control plane on the first Mac. Its own control
   plane stops. Its folders appear under its own heading in every window.

### Remove a server

1. Under **Machines** in the sidebar, right-click the server and choose
   **Remove ‹name›…**, then **Remove**. A swipe to the left on its row does the same.

   It stops connecting, and every window and device stops seeing it. Its agents are left
   running where they are, and `~/.agents-server` on the server is not touched.

### Or add it from a machine provider

If the server is a workspace of a provider you have added (a Docker container, a DigitalOcean
droplet, a Codespace), open **Settings ▸ Machine Providers** and choose **Add as
Host…** beside it. Add a Machine opens over ssh, with the address the provider gives already
filled in. Once the server joins, it is linked to its workspace, so it can be started and
stopped from Dragon Rider. See [Start workspaces from Dragon Rider](start-machines-from-agents.md).

**New Machine…** on a provider's card has **Clone these folders**: git URLs, one a line.
Once the new workspace joins, it clones each one, and they appear under its heading. A
private repository needs git access on the workspace itself.

## When the server is offline

If the server loses its network, or the host stops, **Machines** marks it offline and its
folders go grey. Agents already working there keep working. The host reconnects by
itself when it can, and you see everything that happened meanwhile. **Check Again**, in
its row's menu in the sidebar, asks at once.

A server linked to a provider's workspace shows **Stopped** instead when its workspace is
stopped, with **Start** on its row and over its chats on every screen.

## Updating a server

A server whose host is older than the control plane needs says **Needs an update** in
its row under **Machines** in the sidebar. To update it over ssh:

1. Right-click the server's row, then choose **Update…**.
2. In **Server**, type the server as you reach it over ssh, as when you added it. Give a key
   if the control plane needs one. The control plane keeps neither from the install, so you
   give them again.
3. Click **Update**. If the server's key is new to this Mac, check it, then click **Trust and
   Update**.

The control plane checks that the server is that host, copies its version of Dragon Rider there,
and starts the host again. Its agents, folders and membership stay. It stops the host for a
moment, so do it when no agent there is in the middle of a turn.

A server you added with a command can be updated the same way when you can ssh to it.
Otherwise, add it again: click **Add a Machine…** and run the new command on the server.

## If it doesn't work

- **That is not a join code.** The command was changed on its way. Copy it again.
- **Hosts other than Macs run Linux.** The machine is not Linux.
- **… is not a machine the host is built for.** Dragon Rider hosts need x86-64 or ARM64.
- **This machine has no CA certificates to check the control plane with.** Install
  `ca-certificates` on the server.
- **The download did not match its checksum.** Something between the server and the
  control plane changed the download. Run the command again.
- **The host started but has not joined yet.** Read the log it names. Most often the
  server cannot reach the control plane's address, or the code had run out; add it again
  for a new command.

## Related

- [Folders, hosts and worktrees](../explanation/folders-machines-worktrees.md).
- [The control plane](../explanation/control-plane.md).
- [Start workspaces from Dragon Rider](start-machines-from-agents.md).
