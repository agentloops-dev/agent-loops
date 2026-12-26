---
diataxis: how-to
devices: [mac, iphone, ipad, web]
description: Add AWS EC2, Google Compute Engine, Google Cloud Workstations, DigitalOcean, GitHub Codespaces or Coder as a machine provider, with the credentials each one needs and where they go.
---

# Set up a cloud machine provider

A machine provider starts and stops the machines that your hosts run on. One of your own
machines carries it, such as your Mac, and the control plane sends it each list, start and
stop, so it can start a host that is down (#3398). This page tells you how
to add one for a cloud, and which credentials each cloud needs.

Most clouds have an **API preset**: you give a token or a key, and there is nothing to
install. A **CLI preset** uses the cloud's own CLI, which must be installed and signed in
on the machine that carries the provider.

| Cloud | Through its API | Through its CLI | Its machines |
| --- | --- | --- | --- |
| AWS EC2 Instances | an IAM user's access key | no | instances with a tag, in one region |
| Google Compute Engine VMs | a Google sign-in, the VM's own identity, a credential configuration file or a service account's JSON key | no | VMs with a label, in one project |
| Google Cloud Workstations | no | `gcloud` | one cluster and configuration's workstations |
| DigitalOcean Droplets | an API token | `doctl` | droplets with a tag |
| GitHub Codespaces | a GitHub sign-in (the Agent Loops Dev App) or a GitHub token | `gh` | your codespaces, or one repository's |
| Coder Machines | a session token | `coder` | your Coder machines |

## Where to add one

- **On the Mac:** **Settings ▸ Machine Providers**, in the Control plane group, then
  **Add Provider…**. Choose the cloud from the list (under **Cloud** or **Development
  environments**). For DigitalOcean, Codespaces and Coder, **Connect with** offers **Its API**
  (first) and **Its CLI**. The Mac also adds Docker and your own commands.
- **On the web page:** the **Machine providers** section of Settings, then
  **Add Provider…**.

The iPhone and iPad do not add providers (#2798).

The web page shows the same list, but opens only the API presets: DigitalOcean, Codespaces,
Coder, AWS EC2 and Compute Engine. The other rows say **In the Mac app**. A CLI preset needs a shell where the control plane runs, to install and
sign in the CLI, and a person in a browser has none there.

The control plane runs providers only when it has a folder for them (#3113): `--home`, or
`AGENTS_CONTROL_PROVIDER_HOME`. The control plane on your Mac has one.
`deploy/compose.public.yaml` sets `/data/providers`, in the data volume. A control plane
with several copies runs no providers. When providers are off, the pane and the section
stay, and say why.

Each form fills in its own name, such as "AWS EC2 Instances". Change it in **Name** when
you add more than one of a kind.

**New Machine…** makes a new machine from a provider's card. On the web page, its sheet also
takes an optional repository, which the new machine clones.

## Where the credentials go

You type a token or a key once, and it is never shown again. It goes to the machine that
carries the provider, which keeps it in `~/.agents-secrets/provider-secrets.json`, readable
only by you (#3398). The control plane passes it on once and keeps none. The device that
you typed it on does not keep it either. It is never logged. An API preset sends it only in
a request's header, never in an address.

To change it later, choose **Edit…** on the provider's card. An empty field keeps the one
it has.

## AWS EC2 Instances

AWS EC2 is guided on the Mac (#7802) when the control plane can do it: the row in **Add a
Provider** says **Guided**. One of your machines takes an IAM role that an administrator
makes, and keeps the AWS session. Dragon Rider uses only the EC2 instances that you have,
with a tag. It makes and terminates no instance, and it changes nothing in IAM.

1. In **Add a Provider**, choose **AWS EC2 Instances**.
2. In **Keeps the connection**, choose the machine that takes the role. An EC2 instance uses
   its own instance profile. A machine outside AWS uses an IAM user whose only right is to
   take the role.
3. Give the 12-digit **AWS account**, the **Region**, the **Tag** (default `agents`, and an
   optional value) and the **SSH user** (default `ec2-user`). Choose **Continue**. This
   makes no AWS call.
4. The sheet shows what the administrator makes in IAM: the role name, the external ID, the
   trust policy, the permissions policy and the source policy, each with **Copy**, and
   **Open IAM Console**. **Copy Steps for the Admin** copies all of them. The steps stay
   the same for 30 minutes: close the sheet and come back with the same account, region
   and tag. For a machine outside AWS, give the IAM user's key once first, with **Give
   Key**. It stays on that machine, and the fields clear.
5. Paste the role's ARN into **Role ARN** and choose **Check Role**. The machine reads its
   identity, takes the role, reads the session's account, lists the tagged instances and
   dry-runs Start and Stop. Nothing changes in AWS. When a step fails, the sheet says which
   one and the IAM action it needs. Fix it in IAM, then choose **Check Again**.
6. **Choose a machine** lists the tagged instances, 50 to a page. A row that cannot be set
   up says why: added already, starting or stopping, instance store, or terminated. A
   stopped instance shows who pays and about how much before **Start and Set Up**. An
   instance that is one of your machines already shows **Link**: it keeps its trust.
7. **Set up** starts the instance when it is stopped, checks SSH from the carrier, installs
   Dragon Rider and joins it. When the carrier sees a new SSH host key, compare it with the
   key in the instance's system log, then choose **Trust and Go On**. **Cancel Set-up**
   leaves the instance as it is. Dragon Rider never stops or terminates it for you.

The provider's card says **Connected**, **Needs you**, **Disconnected** or **Offline**, with
the account, region, tag and role. **Reconnect…** connects it again. A provider that uses an
access key shows **Use a Role…**, which converts it in place and keeps its machines.
**Remove…** forgets the connection on the carrier; delete the role in IAM yourself.

### With an access key (manual)

For an account that does not permit a role for this, choose **Use an access key instead
(manual)** on Connect, then **Use an Access Key…**. On a control plane that cannot guide
the set-up, this form is the only one. You need an IAM user's access key. Give the user the smallest policy: it lists the
instances, and starts and stops only the ones with the tag (here `agents`):

```json
{
  "Version": "2012-10-17",
  "Statement": [
    { "Effect": "Allow", "Action": "ec2:DescribeInstances", "Resource": "*" },
    { "Effect": "Allow", "Action": ["ec2:StartInstances", "ec2:StopInstances"],
      "Resource": "arn:aws:ec2:*:*:instance/*",
      "Condition": { "Null": { "aws:ResourceTag/agents": "false" } } }
  ]
}
```

AWS allows `ec2:DescribeInstances` on all instances or none, so it can't be limited.

1. Make the IAM user and its access key in the AWS console.
2. In the form, give **Access key ID** and **Secret access key**.
3. Give the **Region**, such as `us-east-1`.
4. Give the tag key in **Instances tagged** (the Mac) or **Tag** (the Remote and the web
   page). The default is `agents`. Put that tag on each instance that you want.
5. Give the ssh user in **ssh as** or **ssh user**. The default is `ec2-user`.

The control plane signs each request with AWS's Signature Version 4. The secret key is
never sent. Dragon Rider reaches each instance with plain ssh to its public address. The preset
makes and deletes no instances.

## Google Compute Engine VMs

Google Compute Engine is guided on the Mac (#7800) when the control plane can do it: the row
in **Add a Provider** says **Guided**. One of your machines keeps the Google credential and
calls Compute Engine. The control plane keeps none. Dragon Rider turns on no API, and
changes no role, firewall or service account. When one of these is missing, the sheet says
what an administrator must do.

1. In **Add a Provider**, choose **Google Compute Engine VMs**.
2. In **Keeps the connection**, choose the machine that keeps the credential.
3. Give the **Project** ID and the **Zone** for new VMs. You can change both later.
4. Choose one way to connect:
   - **Use This Machine's Identity**: shows only when the machine is a Compute Engine VM.
     It uses the VM's own service account, with no key. The VM's access scopes must include
     Compute Engine.
   - **Connect Google…**: your browser opens Google. Choose the account and **Allow**. Google
     shows a warning, because Dragon Rider is not verified yet.
   - Under **Use another way**: a **Credential configuration file** (an `external_account`
     file from workload identity federation), or a **Service account key** (a JSON key).
5. Choose **Connect**. The sheet goes to **Choose a machine**.
6. Choose the **Project** from the projects the connection can see, or type its ID. The
   sheet checks the project. When Compute Engine is off, the account has no role, or the
   project has no billing account, it shows the fix: **Turn It On in Google Cloud**,
   **Copy Message for Admin** or **Open Billing**, then **Check Again**.
7. Choose the **Zone**, the **Machine** (with its cost, about $N a month, from a table in the
   build) and the **Name**. Under **More options**, change the image and the disk size.
8. Choose **Make VM**. **Set up** shows each step: the VM, the port 22 check, the install
   and the join. When port 22 is closed, copy the `gcloud compute firewall-rules create`
   command for an administrator. **Re-run** sets up the same VM again: a retry never makes
   a second VM.

The account needs Compute Instance Admin (v1) on the project. Google bills the exact amount
for each VM while it runs, and for its disk while it exists. To stop paying, delete the VM.

### With a service account key (manual)

On a control plane that can't guide it, and on the Remote and the web page until #7803, you
need a service account's JSON key. Give the service account the smallest role:

- To list, start and stop: `compute.instances.list`, `compute.instances.start` and
  `compute.instances.stop`.
- To make and delete VMs with **New Machine…** as well: `compute.instances.create`,
  `compute.instances.delete`, `compute.instances.setMetadata`,
  `compute.instances.setLabels`, `compute.disks.create`, `compute.subnetworks.use` and
  `compute.subnetworks.useExternalIp`.

1. Make the service account and a JSON key for it in the Google Cloud console.
2. Give the key. On the Mac, choose **Choose Key File…** next to **Service account key**.
   On the Remote and the web page, paste the key's JSON in **Service account key (JSON)**.
3. Give the **Folder** and the **Zone**, such as `europe-west2-a`.
4. Give the label key in **VMs labelled** (the Mac) or **Label**. The default is `agents`.
5. Give the ssh user. The default is `agents`.
6. To make VMs from Dragon Rider, give a public key in **ssh key for new VMs** (the Mac) or
   **ssh public key**. A new VM lets in that key for the `agents` user.

The control plane gets an access token from the key, and keeps the token until a minute
before it ends. The key itself is never sent. ssh goes to each VM's external address, so
the network must let in port 22. A static address keeps the address the same after a stop.

A VM made with **New Machine…** makes the user `agents` with your key on its first boot,
and installs Dragon Rider as that user, never as root. Its boot disk is deleted with the VM.

## Google Cloud Workstations

This one is on the Mac only, through `gcloud`. It has no API preset.

1. On the Mac that runs the control plane, install `gcloud` and sign it in.
2. Add a host to your ssh config that reaches the workstation's port 22 through
   `gcloud workstations start-tcp-tunnel`.
3. In the form, give the **Cluster**, the **Configuration** and the **Region**. **Folder**
   is optional: without it, `gcloud`'s default is used.
4. In **ssh**, give the host from your ssh config.

A workstation makes a new ssh host key each time it starts. After a Start that the control
plane made, its ssh start takes the new key and pins it again. At any other time a changed
key is refused. See [Integrations](../reference/integrations.md#machine-providers) for
its state.

## DigitalOcean Droplets

DigitalOcean is guided (#6074): you connect your account with clicks, and copy no token.

1. In **Add a Provider**, choose **DigitalOcean Droplets** (the row says **Guided**).
2. In **Keeps the connection**, choose the machine that keeps the connection. The token
   stays on that machine, never on the control plane. With one machine, the sheet shows
   its name. With none, add a machine first.
3. Choose **Connect DigitalOcean…**. Your browser opens DigitalOcean's consent page (on the
   Mac, in a sign-in window; on the web page, in a new window). Sign in, choose the team,
   and choose **Authorize**. The sheet says **Waiting for DigitalOcean…** until the browser
   comes back, and **Open the Page Again** opens the page again.
4. The sheet closes, and the provider's card says **Connected**, with the account and the
   team. **New Droplet** on the card makes a droplet (below).

When it does not connect, the sheet says why and gives one button: **Connect
DigitalOcean…** after a Deny, a sign-in that took too long or fewer permissions than Agent
Loops needs; **Add a Payment Method** and **Check Again** when the account cannot make
droplets yet.

Dragon Rider asks for these scopes: droplet create, read, update and delete; ssh_key create
and read; regions read; sizes read; tag create; and account read.

**Use an API token instead**, under **Connect DigitalOcean…**, is for a team that does not
let a person authorise apps. Make a token with the scopes above in the DigitalOcean control
panel, under API, give it in **API token**, and choose **Connect with Token**.

On the card, **Reconnect…** connects again, on the same machine. When DigitalOcean stops
taking the connection (you removed Dragon Rider under **Authorized Applications**, or a
refresh failed), the card says **Disconnected**: "DigitalOcean disconnected Dragon Rider.
Reconnect to start and stop its droplets." **Remove…** revokes the connection at
DigitalOcean. The droplets stay: delete them on DigitalOcean to stop paying for them.

A provider added before #6074 with a tag and an ssh user keeps them: **Edit…** gives its
token again.

**New Droplet** on the provider's card makes a droplet in one click (#6577). Beside it, the
card shows the region, the size and the monthly price that it uses: the ones you chose last
on this provider, or else the nearest region and the recommended size. Each step shows on
the droplet's row until it joins. Then the card says that it is ready, with **Open
Machine**. **Change…** beside **New Droplet** opens the whole form, where you choose
(#6073):

- **Region** and **Size** come from your account. The region nearest the machine that
  keeps the token is first. The sizes are DigitalOcean's Basic sizes, with DigitalOcean's
  monthly and hourly prices. The recommended size is `s-2vcpu-4gb` (2 vCPUs, 4 GB),
  enough for 2 or 3 agents at once. When the account does not answer, the form has plain
  text fields.
- **Image** is `ubuntu-24-04-x64`. Choose an image with systemd.
- **An SSH key for Dragon Rider.** The machine that keeps the token makes a key pair in
  `machine-settings/providers/agent-loops-ssh/` in its
  [local data root](../explanation/architecture.md#where-the-data-is-kept). It adds the
  public key to your account. Each new droplet gets this key, so DigitalOcean sends no
  root password. To connect, run `ssh -i <data-root>/machine-settings/providers/agent-loops-ssh/id_ed25519 agents@<address>`
  with the path to that machine's data root. A token without the SSH key scopes makes
  droplets without a key.
- For a droplet made with the old key, use `~/.agents/providers/agent-loops-ssh/id_ed25519`.
  Dragon Rider keeps that file in place.

The first boot makes a user `agents` with root's ssh keys and installs Dragon Rider as that
user, never as root. The machine's set-up shows each step as it goes: the key, the
droplet (its region, size and price), its start, the install and the join. When
DigitalOcean refuses a step, the step shows DigitalOcean's words and says whether a
droplet was made.

A `doctl` provider that you added before #6074 still works: `doctl` must be signed in on the
machine that carries it.

## GitHub Codespaces

GitHub Codespaces is guided on the Mac (#7789) when the control plane can do it: the row in
**Add a Provider** says **Guided**. It connects with GitHub's device flow for the Agent Loops
Dev GitHub App. One of your machines keeps the GitHub token, and runs `gh` for the
codespaces with it. The control plane keeps no token.

1. In **Add a Provider**, choose **GitHub Codespaces**.
2. In **Keeps the connection**, choose the machine that keeps the token.
3. Choose **Connect GitHub…**. The sheet shows a code. Choose **Copy Code and Open GitHub**,
   paste the code on GitHub's page, and choose **Authorize**. The sheet waits until you do,
   or until the code ends (about 15 min).
4. When Agent Loops Dev is not installed on your account or an organization yet, the sheet
   says so. Choose **Install on GitHub**, install it on the repositories for your agents,
   then choose **Check Again**. For an organization, send its owner the link
   (**Copy Link**).
5. In **Choose a machine**, choose the **Repository** (the repositories where the App is
   installed), the **Machine type** (the types the repository's policy permits, with
   GitHub's list price) and the **Name**. The sheet says who pays (GitHub's billable owner).
   Under **More options**, change when GitHub stops it when idle. For a repository after the
   first, GitHub chooses the machine type.
6. Choose **Make Codespace**. **Set up** shows each step: the codespace, the install over
   `gh codespace ssh`, and the join. A failed step has **Re-run**, which uses the same
   codespace. You can close the sheet: the set-up goes on.

The App gives Dragon Rider Codespaces permissions only: no code and no keys. **Reconnect…**
on the card connects again. **Remove** forgets the token; it ends by itself in 8 hours, or
revoke Agent Loops Dev on GitHub (Settings ▸ Applications). An organization that allows no
GitHub Apps uses **Use a Token or the GitHub CLI…**, the manual form below.

Through its API, you need a GitHub token: a fine-grained one with Codespaces lifecycle
admin (read and write), or a classic one with the `codespace` scope.

1. Make the token on github.com, under Settings ▸ Developer settings.
2. Give it in **Token** (the Mac) or **GitHub token**.
3. In **Repository**, give `owner/name` for one repository's codespaces, or leave it empty
   for all of yours.
4. On the Mac that runs the control plane, run
   `gh codespace ssh --config >> ~/.ssh/config`. A control plane in the `agents-control`
   image needs nothing: the image has `ssh` and `gh`, and the control plane writes each
   codespace's ssh host itself, with the provider's token (#3347).

A codespace has no ssh port of its own, so ssh still goes through `gh`. When the machine that
runs the control plane has no `gh`, the provider's card says "needs gh for ssh". It can make a codespace from a repository, or from GitHub's blank template, `github/codespaces-blank`, when you give no repository, but it can't install
Dragon Rider on its first boot: add it with **Add as Host…** on the Mac.

Through its CLI, install `gh` and sign it in.

## Coder Machines

Through its API, you need your deployment's address and a session token.

1. Make the token with `coder tokens create`.
2. Give the address in **Deployment**, such as `https://coder.example.com`.
3. Give the token in **Session token**.
4. On the Mac that runs the control plane, sign `coder` in with `coder login <address>`,
   then run `coder config-ssh`. The control plane installs Dragon Rider on a Coder machine
   over the `coder.<name>` host that it writes.

ssh still goes through `coder`, so the card says "needs coder for ssh" when the machine that
runs the control plane has no `coder`.

Through its CLI, install `coder`, sign it in, and run `coder config-ssh`.

## After you add it

When you choose **Add**, the control plane checks that the provider lists its machines.
If it can't, it says why, in the cloud's own words. The provider's card then shows its
machines, and you can link each one to a host. See
[Start machines from Dragon Rider](start-machines-from-agents.md).

Machine providers need a control plane with one copy, such as the one on your Mac. A
control plane with several copies does not run them yet.

## See also

- [Add a machine provider](add-a-machine-provider.md): your own commands.
- [Machine providers](../reference/machine-providers.md): every preset's parameters
  and the contract.
- [Start machines from Dragon Rider](start-machines-from-agents.md)
