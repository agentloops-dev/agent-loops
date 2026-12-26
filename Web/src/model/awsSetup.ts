// The guided AWS EC2 set-up on the web (#7804, wireframes W1–W6 of #7792), as the window's
// AWSSetupWords.swift (#7802): the words of Connect, Choose a machine and Set up, and of the
// provider's card, and the small choices behind them. The carrier keeps every credential: an IAM
// user's access key passes once through providers/awsConnectCheck, and the page keeps none.
import type {
  MachineAWSSetupStart, ProviderAWS, ProviderAWSAttempt, ProviderAWSCheck, ProviderAWSInstance, ProviderAWSInstances, ProviderSummary,
} from "../protocol/generated";
import { fromWireDate } from "../protocol/dates";
import { coderMakers } from "./coderSetup";
import { googleMakers } from "./googleSetup";

/** The preset a guided connection uses (#9950): the same as the manual one. */
export const awsPreset = "aws-ec2-api";
export const defaultTag = "agents";
export const defaultUser = "ec2-user";

export const awsWords = {
  steps: ["Connect", "Choose a machine", "Set up"] as const,
  title: "AWS EC2 Instances",
  // W1
  rowSummary: "Use the EC2 instances you have, with a role. Dragon Rider makes no instance.",
  // W2
  intro: "Dragon Rider puts agents on EC2 instances that you have, and starts and stops them. It makes no instance and changes nothing in IAM.",
  howItWorks: "How it works",
  keeps: "Keeps the connection",
  keepsHelp: "This machine takes the role and keeps the AWS session. It must reach AWS and, over SSH, the instances.",
  noMachine: "Add a machine first. One of your machines keeps the AWS connection: it takes the role, calls EC2 and installs Dragon Rider over SSH.",
  account: "AWS account",
  accountPrompt: "123456789012",
  accountHelp: "The 12-digit ID of the account that has the instances.",
  region: "Region",
  tagKey: "Tag",
  tagValue: "Tag value",
  tagValuePrompt: "any",
  tagHelp: "Only instances with this tag show, and only they can be started and stopped.",
  sshUser: "SSH user",
  continueToRole: "Continue",
  change: "Change…",
  manualInstead: "Use an access key instead (manual)",
  manualLead: "For an account that does not permit roles for this. Dragon Rider keeps an IAM user’s access key on the machine that keeps the connection, and starts and stops tagged instances with it. You add each machine yourself.",
  useAccessKey: "Use an Access Key…",
  // W2b
  roleName: "Role name",
  externalID: "External ID",
  trustedEntity: "Trusted entity",
  trustPolicy: "Trust policy",
  permissionsPolicy: "Permissions policy",
  sourcePolicy: "Source policy",
  sourcePolicyHelp: "Attach this to the instance profile’s role, or to the IAM user: its only right is to take the role.",
  openConsole: "Open IAM Console",
  copy: "Copy",
  copyAll: "Copy Steps for the Admin",
  roleARN: "Role ARN",
  roleARNPrompt: "arn:aws:iam::123456789012:role/…",
  roleARNHelp: "The administrator gives you the role’s ARN when it is made.",
  check: "Check Role",
  checkAgain: "Check Again",
  startAgain: "Start Again",
  accessKeyID: "Access key ID",
  secretAccessKey: "Secret access key",
  giveKey: "Give Key",
  userKeyLead: (machine: string | undefined) =>
    `${machine ?? "This machine"} is not in AWS. An administrator makes an IAM user with no console access and one access key, with only the source policy. You give its key once: it stays on ${machine ?? "this machine"}.`,
  keyKept: (machine: string | undefined) => `✓ ${machine ?? "The machine"} keeps the IAM user’s key. Now make the role with the trust policy below.`,
  checking: (machine: string | undefined) => `${machine ?? "The machine"} is checking the role: four reads and two dry runs. Nothing changes in AWS.`,
  // W3
  newMachine: "New machine",
  yourInstances: "Your instances",
  makesNone: "This release makes no instance. Tag an instance in AWS to see it here.",
  limited: "More than 500 instances have this tag. Connect again with a tag value to see fewer.",
  more: "More Instances",
  tryAgain: "Try Again",
  reconnect: "Reconnect…",
  openEC2: "Open EC2 Console",
  prices: "EC2 prices",
  // W4
  setUp: "Set-up",
  startStep: "Start instance",
  trust: "Trust and Go On",
  rerun: "Re-run",
  close: "Close",
  closeNote: "You can close this: the set-up goes on, and the provider’s card shows it.",
  cancelSetup: "Cancel Set-up",
  keepRunning: "Cancel and Keep It Running",
  keepAsIs: "Cancel Set-up",
  starting: "Starting…",
  // W5
  readyLine: "Agents can work on it now. Dragon Rider starts it again when a session needs it, and can stop it when it is idle.",
  linked: "Linked. It keeps its trust.",
  addAnother: "Set Up Another Instance",
  done: "Done",
  showMachine: "Show Machine",
  // W6
  connectedChip: "Connected",
  useRole: "Use a Role…",
  useRoleNote: "This provider uses an access key. Use a role instead: its machines and links stay.",
};

/** A 12-digit AWS account ID, with spaces and dashes left out; undefined when it is not one. */
export function accountID(typed: string): string | undefined {
  const digits = typed.replace(/[\s-]/g, "");
  return /^[0-9]{12}$/.test(digits) ? digits : undefined;
}

/** iam_user: the carrier has no source key yet, so the trust policy is not known. */
export function needsSourceKey(attempt: ProviderAWSAttempt): boolean {
  return attempt.sourceMode === "iam_user" && attempt.sourceKeyGiven !== true;
}

export function adminTitle(attempt: ProviderAWSAttempt): string {
  return `An administrator of account ${attempt.account} makes the role ${attempt.instructions.roleName} in IAM.`;
}

export function sourceLine(attempt: ProviderAWSAttempt): string {
  const machine = attempt.machineName ?? "The machine";
  if (attempt.sourceMode === "instance_profile") {
    return `${machine} is an EC2 instance: it takes the role with its own instance profile${attempt.sourcePrincipal ? ` (${attempt.sourcePrincipal})` : ""}.`;
  }
  return `${machine} is not in AWS: it takes the role as an IAM user whose only right is sts:AssumeRole on this role.`;
}

/** The steps an admin does, as Copy Steps for the Admin copies them. */
export function adminSteps(attempt: ProviderAWSAttempt): string {
  const steps = attempt.instructions;
  const lines = [
    `In IAM for account ${attempt.account}, make the role ${steps.roleName}:`,
    "1. Trusted entity: custom trust policy:",
    steps.trustPolicy ?? "(the trust policy shows once the IAM user's key is given)",
    "2. Permissions: an inline policy:",
    steps.permissionsPolicy,
    "3. On the source (the carrier's instance profile role, or the IAM user), this policy only:",
    steps.sourcePolicy,
    "4. Give the role's ARN back.",
    `IAM Console: ${steps.consoleUrl}`,
  ];
  if (attempt.sourceMode === "iam_user") {
    lines.splice(1, 0, "0. Make an IAM user with no console access and one access key; give its key once to the person who connects.");
  }
  return lines.join("\n");
}

export function expiresLine(attempt: ProviderAWSAttempt, now = Date.now()): string {
  const minutes = Math.ceil((fromWireDate(attempt.expiresAt).getTime() - now) / 60_000);
  return minutes <= 0 ? "These steps ended. Start again." : `These steps stay the same for ${minutes} min. Close the sheet and come back to them.`;
}

/** A check step's name. */
export function checkName(name: string): string {
  switch (name) {
    case "source_identity": return "Who the carrier is";
    case "assume_role": return "Take the role";
    case "session_identity": return "The session’s account";
    case "describe": return "List tagged instances";
    case "start_dry_run": return "Start, as a dry run";
    case "stop_dry_run": return "Stop, as a dry run";
    default: return name;
  }
}

/** What a check step's state shows as. */
export function checkLine(check: ProviderAWSCheck): string {
  let line = check.state === "passed" ? "Passed" : check.state === "skipped" ? "Skipped" : "Failed";
  if (check.detail) line += ` · ${check.detail}`;
  if (check.state === "failed" && check.action) line += ` · needs ${check.action}`;
  return line;
}

/** What a refusal offers next. */
export type AWSFix = "checkAgain" | "startAgain" | "other";

/** A failed check's words and its one fix, by the attempt's reason (W2 failed states). */
export function awsRefusal(reason: string | undefined, problem: string | undefined, attempt: ProviderAWSAttempt | undefined): { text: string; fix: AWSFix } {
  const machine = attempt?.machineName ?? "The machine";
  const role = attempt?.instructions.roleName ?? "the role";
  const words = problem || undefined;
  switch (reason) {
    case "trust_denied":
      return { text: `AWS did not let ${machine} take ${role}. Check the trust policy names the source and the external ID exactly, then Check Again.`, fix: "checkAgain" };
    case "source_invalid":
      return attempt?.sourceMode === "iam_user"
        ? { text: `${machine} could not use the IAM user’s key. Give the key again, as the administrator made it.`, fix: "checkAgain" }
        : { text: `${machine} could not read its own AWS identity: check its instance profile, then Check Again.`, fix: "checkAgain" };
    case "account_mismatch":
      return { text: words ?? `The role is in another account than ${attempt?.account ?? "the one you chose"}.`, fix: "startAgain" };
    case "needs_permission": {
      const action = attempt?.checks?.find((c) => c.state === "failed" && c.action)?.action;
      return { text: action ? `The role cannot do ${action}. Add it to the permissions policy, then Check Again.` : words ?? "The role is missing a permission. Add it, then Check Again.", fix: "checkAgain" };
    }
    case "unreachable": return { text: words ?? `${machine} cannot reach AWS. Check its network, then Check Again.`, fix: "checkAgain" };
    case "carrier_offline": return { text: `${machine}, which keeps the connection, is offline. Check Again when it is back.`, fix: "checkAgain" };
    case "duplicate": return { text: words ?? "Another provider already connects this account, region and tag.", fix: "other" };
    case "expired": return { text: "These steps waited more than 30 minutes and ended. Start again: the role can stay.", fix: "startAgain" };
    case "cancelled": return { text: "This connection was cancelled. Start again.", fix: "startAgain" };
    default: return { text: words ?? "AWS did not accept the role. Check Again.", fix: "checkAgain" };
  }
}

export function can(aws: ProviderAWS, action: "list" | "start" | "stop"): boolean { return aws.capabilities?.includes(action) === true; }

/** What the role may do, and what it may not. */
export function rights(aws: ProviderAWS): string {
  const may = (["list", "start", "stop"] as const).filter((a) => can(aws, a));
  return `can ${may.length ? may.join(", ") : "no EC2 action"}; cannot make, terminate or change instances, keys or security groups`;
}

export function tag(key: string, value: string | undefined): string { return value ? `${key}=${value}` : key; }

export function checked(aws: ProviderAWS): string {
  return `✓ Account ${aws.account} · ${aws.region} · tag ${tag(aws.tagKey, aws.tagValue)} · ${rights(aws)}`;
}

// W3: Choose a machine.

export function reading(aws: ProviderAWS | undefined): string {
  return `Reading instances with tag ${aws ? tag(aws.tagKey, aws.tagValue) : defaultTag}…`;
}

export function emptyLine(aws: ProviderAWS): string {
  return `No instance in ${aws.region} has the tag ${tag(aws.tagKey, aws.tagValue)}. Add the tag to an EBS-backed instance in AWS, then Check Again.`;
}

export function stateWords(state: string): string {
  switch (state) {
    case "pending": return "starting";
    case "shutting-down": return "terminating";
    default: return state;
  }
}

/** Why a row cannot be chosen, or undefined when it can. */
export function unusable(instance: ProviderAWSInstance): string | undefined {
  switch (instance.eligibility) {
    case "eligible": case "enrolled": return undefined;
    case "linked": return `Added as ${instance.machineName ?? "a machine"}`;
    case "transitional": return "wait, then refresh";
    case "instance_store": return "instance store: Dragon Rider cannot stop and start it";
    case "gone": return "terminated";
    default: return instance.eligibility;
  }
}

/** A row's line: its ID, type, state and address, or why it cannot be set up. */
export function instanceLine(instance: ProviderAWSInstance): string {
  const parts = [instance.instanceId];
  if (instance.instanceType) parts.push(instance.instanceType);
  parts.push(stateWords(instance.state));
  const why = unusable(instance);
  const address = instance.publicIp ?? instance.privateIp;
  if (why) parts.push(why);
  else if (address) parts.push(address);
  return parts.join(" · ");
}

export function instanceTitle(instance: ProviderAWSInstance): string { return instance.name || instance.instanceId; }

/** The primary for the chosen row: Set Up, Start and Set Up, or Link. */
export function primary(instance: ProviderAWSInstance | undefined): string {
  if (!instance) return "Set Up";
  if (instance.eligibility === "enrolled") return "Link";
  return instance.state === "stopped" ? "Start and Set Up" : "Set Up";
}

export function linkLine(instance: ProviderAWSInstance): string {
  return `${instanceTitle(instance)} is already your machine ${instance.machineName ?? ""}. Link keeps its trust: no install, no digits.`;
}

/** Why a read gave no page, by its reason; undefined when it gave one. */
export function pageProblem(page: ProviderAWSInstances, machine: string | undefined): string | undefined {
  if (!page.reason) return undefined;
  switch (page.reason) {
    case "throttled": return `AWS asked Dragon Rider to slow down. The list reads again in ${page.retryAfterSeconds ?? 30} s.`;
    case "needs_permission": return "The role cannot list instances any more (ec2:DescribeInstances). The last list stays.";
    case "disconnected": return `AWS no longer lets ${machine ?? "the machine"} take the role. Reconnect to list instances.`;
    case "carrier_offline": return `${machine ?? "The machine"} keeps the AWS connection and is offline. The last list stays.`;
    case "expired": return "The list changed since it was read. Try Again.";
    default: return page.problem ?? "AWS did not answer. The last list stays.";
  }
}

/** Whether a read's reason needs Reconnect…, not Try Again. */
export function needsReconnect(reason: string | undefined): boolean { return reason === "disconnected"; }

/**
 * Approximate on-demand list prices in US dollars an hour for common Linux instance types, in US
 * East (N. Virginia), as the window's (Decided at gate 2 of #7792: a small bundled table; the role
 * has no Pricing API right).
 */
export const awsHourly: Record<string, number> = {
  "t3.micro": 0.0104, "t3.small": 0.0208, "t3.medium": 0.0416, "t3.large": 0.0832, "t3.xlarge": 0.1664,
  "t3.2xlarge": 0.3328, "t4g.micro": 0.0084, "t4g.small": 0.0168, "t4g.medium": 0.0336, "t4g.large": 0.0672,
  "t4g.xlarge": 0.1344, "t4g.2xlarge": 0.2688, "m7i.large": 0.1008, "m7i.xlarge": 0.2016,
  "m7i.2xlarge": 0.4032, "m7g.large": 0.0816, "m7g.xlarge": 0.1632, "m7g.2xlarge": 0.3264,
  "c7i.large": 0.0893, "c7i.xlarge": 0.1785, "c7g.large": 0.0725, "c7g.xlarge": 0.145,
};

export const pricesPage = "https://aws.amazon.com/ec2/pricing/on-demand/";

/** The cost box before Start and Set Up: who pays, and about how much when the type is known. */
export function cost(instance: ProviderAWSInstance, account: string): string {
  const pays = `AWS bills account ${account} while ${instanceTitle(instance)} runs, and for its disks while it is stopped.`;
  const price = instance.instanceType ? awsHourly[instance.instanceType] : undefined;
  if (price === undefined) return pays;
  const each = price.toLocaleString("en-US", { style: "currency", currency: "USD", minimumFractionDigits: 2, maximumFractionDigits: 4 });
  return `${instance.instanceType} costs about ${each} an hour on demand in US East (N. Virginia); other regions and disks differ. ${pays}`;
}

export function startNote(instance: ProviderAWSInstance): string {
  return `${instanceTitle(instance)} is stopped. Start and Set Up starts it first.`;
}

// W4: Set up.

export function startLine(start: MachineAWSSetupStart | undefined): string {
  switch (start?.state) {
    case "running": return "Starting; AWS shows it running in a minute or two";
    case "done": return "Running";
    case "failed": return start.error ?? "AWS did not start it";
    default: return "Waiting";
  }
}

export function trustTitle(instance: string): string { return `Is this ${instance}’s SSH host key?`; }
export function trustLine(fingerprint: string): string {
  return `The carrier read this key from the instance: ${fingerprint}. Compare it with the key in the instance’s system log (EC2 Console ▸ Actions ▸ Monitor ▸ Get system log). Trust it only when they are the same.`;
}

export function cancelTitle(name: string): string { return `Cancel the set-up of ${name}?`; }
export function cancelMessage(name: string, running: boolean): string {
  return running
    ? `Dragon Rider stops the set-up. ${name} stays running, and AWS bills for it while it runs: stop it in the EC2 Console if you do not want it. Dragon Rider never terminates it.`
    : `Dragon Rider stops the set-up. ${name} stays as it is. Dragon Rider never terminates it.`;
}

export function cancelledLine(name: string): string { return `Set-up of ${name} was cancelled. The instance stays as it was.`; }
export function failedNote(name: string): string {
  return `${name} stays as it is: Dragon Rider changes no security group and adds no key. Fix it in AWS, then Re-run.`;
}
export function readyTitle(name: string): string { return `${name} is ready.`; }

/** The EC2 Console's page for one instance. */
export function instancePage(region: string, instance: string): string {
  return `https://${region}.console.aws.amazon.com/ec2/home?region=${region}#InstanceDetails:instanceId=${instance}`;
}

/** The EC2 Console's instance list in a region. */
export function instancesPage(region: string): string {
  return `https://${region}.console.aws.amazon.com/ec2/home?region=${region}#Instances:`;
}

// W6: the card.

export function awsChip(aws: ProviderAWS, machineOffline: boolean): string {
  if (machineOffline) return "Offline";
  switch (aws.state) {
    case "connected": return awsWords.connectedChip;
    case "disconnected": return "Disconnected";
    case "needs_permission": return "Needs you";
    case "carrier_offline": return "Offline";
    case "unreachable": return "Unreachable";
    default: return "Checking";
  }
}

function roleOf(arn: string): string { return arn.split("/").pop() ?? arn; }

/** "Account 123456789012 · us-east-1 · tag agents · role AgentLoopsEC2-agents". */
export function awsAccountLine(aws: ProviderAWS): string {
  return `Account ${aws.account} · ${aws.region} · tag ${tag(aws.tagKey, aws.tagValue)} · role ${roleOf(aws.roleArn)}`;
}

/** The card's note for a state that needs the person. */
export function awsNote(aws: ProviderAWS, machine: string | undefined, machineOffline: boolean): string | undefined {
  if (machineOffline || aws.state === "carrier_offline") {
    return `${machine ?? "The machine"} keeps the AWS connection and is offline. Instances cannot start or stop until it is back.`;
  }
  switch (aws.state) {
    case "disconnected":
      return `AWS no longer lets ${machine ?? "the machine"} take the role: the trust, the external ID or the IAM user’s key changed. Fix it in IAM, or Reconnect.`;
    case "needs_permission": {
      const missing = (["start", "stop"] as const).filter((a) => !can(aws, a)).map((a) => `ec2:${a[0]!.toUpperCase()}${a.slice(1)}Instances`);
      return missing.length
        ? `The role cannot do ${missing.join(" or ")}. The rest works: add it in IAM, then Reconnect.`
        : "AWS refused an action the role needs. The rest works.";
    }
    case "unreachable": return `${machine ?? "The machine"} cannot reach AWS. The last list stays.`;
    default: return undefined;
  }
}

/** "1 instance setting up": a set-up in progress shows on the card after Close (W6). */
export function settingUpLine(provider: ProviderSummary): string | undefined {
  const making = provider.workspaces.filter((w) => w.setupId && w.joining === true).length;
  if (!making) return undefined;
  return making === 1 ? "1 instance setting up" : `${making} instances setting up`;
}

/** Remove's note (Decided at gate 2 of #7792). */
export function awsRemoveNote(aws: ProviderAWS, machine: string | undefined): string {
  return `Dragon Rider forgets the connection on ${machine ?? "its machine"}. The instances and machines stay, with no start or stop. Dragon Rider changes nothing in IAM: delete the role ${roleOf(aws.roleArn)} there, and revoke its sessions for an urgent cut-off.`;
}

/** The provider's name. */
export function awsProviderName(account: string, region: string): string { return `AWS ${account} ${region}`; }

/** A guided AWS EC2 provider: one with an AWS connection. */
export function isGuidedAWS(provider: ProviderSummary): boolean { return !!provider.aws && provider.preset === awsPreset; }

/** A manual aws-ec2-api provider that Use a Role… can convert. */
export function isManualAWS(provider: ProviderSummary): boolean { return !provider.aws && provider.preset === awsPreset; }

/** The guided AWS providers New Machine sets instances up from, as the window's makers (#7802). */
export function awsMakers(providers: readonly ProviderSummary[]): ProviderSummary[] {
  return providers.filter((p) => isGuidedAWS(p) && p.mayUse !== false && !p.machineOffline && !p.capabilities.includes("create"));
}

/**
 * The guided provider a New Machine ask opens at Choose a machine (#7805, #7804, #7803), or undefined
 * for the plain New Machine sheet: the asked provider, else the default of the providers that make
 * machines, the guided Coder and AWS ones among them. A guided Google provider makes machines as a
 * plain one does, and opens its own Choose a machine when the control plane has providers.google/3
 * (`google`).
 */
export function guidedAsk(providers: readonly ProviderSummary[], asked: string | undefined, google = false):
  { kind: "coder" | "aws" | "google"; provider: string } | undefined {
  const coder = coderMakers(providers);
  const aws = awsMakers(providers);
  const gce = google ? googleMakers(providers) : [];
  const guided = [...coder, ...aws, ...gce];
  const kind = (p: ProviderSummary) => ({ kind: aws.includes(p) ? "aws" as const : gce.includes(p) ? "google" as const : "coder" as const, provider: p.id });
  if (asked) {
    const found = guided.find((p) => p.id === asked);
    return found ? kind(found) : undefined;
  }
  const plain = providers.filter((p) => p.capabilities.includes("create") && p.mayUse !== false);
  const chosen = [...plain, ...guided].find((p) => p.default) ?? (plain.length ? undefined : guided[0]);
  return chosen && guided.includes(chosen) ? kind(chosen) : undefined;
}
