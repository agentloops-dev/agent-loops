// The guided Coder set-up on the web (#7805, wireframes W1–W6 of #7791), as the window's
// CoderSetupWords.swift (#7801): the words of Connect, Choose a machine and Set up, and of the
// provider's card. The carrier keeps every credential: a token passes once through
// providers/stage, and the OAuth code goes to providers/oauthFinish.
import type {
  CoderCreateAccess, CoderOperation, CoderTemplate, CoderTemplateInputs, CoderWorkspace, ProviderCoder, ProviderConnectMethod,
  ProviderDiscovered, ProviderSummary,
} from "../protocol/generated";
import { fromWireDate } from "../protocol/dates";

/** The preset a guided connection makes (#9829). */
export const coderPreset = "coder-api";

/** The host of a deployment's address, for the words: `coder.acme.dev`. */
export function coderHost(deployment: string): string {
  const trimmed = deployment.trim();
  try {
    const u = new URL(trimmed.includes("://") ? trimmed : "https://" + trimmed);
    return u.host || trimmed;
  } catch {
    return trimmed;
  }
}

export const operateScopes = ["coder:workspaces.operate", "workspace:ssh", "user:read"];
export const createScopes = ["coder:workspaces.create", "organization:read", "workspace:ssh", "user:read"];

export const coderWords = {
  steps: ["Connect", "Choose a machine", "Set up"] as const,
  // W1
  guidedChip: "Guided",
  rowSummary: "Connect your Coder deployment; use a workspace or make one from a template.",
  // W2
  title: "Coder Workspaces",
  intro: "Dragon Rider puts agents on your Coder workspaces, and starts and stops them.",
  howItWorks: "How it works",
  deployment: "Deployment",
  deploymentPrompt: "https://coder.example.com",
  check: "Check",
  checkAgain: "Check Again",
  keeps: "Keeps the connection",
  keepsHelp: "The Coder key stays on this machine. It must reach the deployment.",
  noMachine: "Add a machine first. The Coder key stays on one of your machines. That machine calls Coder and runs coder ssh to install Dragon Rider on the workspace.",
  signIn: "Sign In with Coder…",
  consent: "Coder asks you to approve: run and stop your workspaces, ssh to them, read your name. No admin rights, no templates, no delete.",
  consentCreate: "Coder asks you to approve: run, stop and make your workspaces, ssh to them, read your name and organization. No admin rights, no template changes, no delete.",
  makeToo: "Also make workspaces from templates",
  oauthApp: "Use the OAuth app an admin registered",
  clientID: "Client ID",
  clientSecret: "Client secret",
  clientHelp: "With none, the machine registers its own app, when an admin has turned on dynamic client registration. The secret stays on the machine that keeps the connection.",
  tokenInstead: "Use a scoped token instead",
  sessionInstead: "Use a session token (all of your account’s rights)",
  cliInstead: "Use the Coder CLI on this machine (manual)",
  checking: (machine: string, deployment: string) => `${machine} is checking ${coderHost(deployment)}: version, sign-in methods, scopes…`,
  // W2b
  waiting: (deployment: string) => `Waiting for ${coderHost(deployment)}…`,
  waitingHelp: "Sign in on Coder (your company’s sign-in, GitHub or a password), then choose Allow. Come back here when you are done. This ends in 10 min.",
  openAgain: "Open Coder Again",
  asksFor: (scopes: readonly string[]) => `Dragon Rider asks for: ${scopes.join(" · ")}.`,
  popupBlocked: "The browser did not open Coder’s page. Let this page open windows, then choose Open Coder Again.",
  // W2c
  adminTitle: (deployment: string) => `Ask an admin of ${coderHost(deployment)} to turn on sign-in for Dragon Rider.`,
  adminIntro: "Coder can let you sign in here, but this deployment does not have it on. An admin does these steps once:",
  copySteps: "Copy Steps for the Admin",
  adminAfter: "You can connect now with a scoped token. When the admin is done, choose Reconnect on the provider.",
  useToken: "Use a Scoped Token",
  oauthApps: "OAuth apps in Coder",
  // W2d
  tokenLead: "Make a token with the Coder CLI, with these scopes and a life of 7 days. Coder lets an owner make tokens of at most 7 days unless an admin changes it. Coder’s token page makes tokens with all of your rights, so do not use it for this.",
  tokenRun: "Run this in a terminal:",
  tokenField: "Token",
  tokenHelp: (machine: string) => `Dragon Rider checks the token on ${machine} and does not show it again.`,
  connectWithToken: "Connect with Token",
  copy: "Copy",
  // W2e
  sessionWarning: (deployment: string) => `A session token can do all that your account can do on ${coderHost(deployment)}, also delete workspaces and change templates. Dragon Rider uses only start, stop, ssh and make. A session can end sooner than you think: the deployment’s rules say when; then you connect again.`,
  sessionField: "Session token",
  sessionHelp: "From coder login --token, or a token made on Coder’s token page.",
  sessionUnderstood: "I understand that this token has all my rights",
  connectWithSession: "Connect with Session Token",
  tokensInCoder: "Tokens in Coder",
  // W2f
  cliLead: (machine: string) => `Dragon Rider runs coder on ${machine} and uses its sign-in. Use it when your deployment permits no tokens. You make workspaces in Coder; Dragon Rider lists, starts and stops them.`,
  cliRun: (machine: string) => `First run this in a terminal on ${machine}:`,
  cliCommand: (deployment: string) => `coder login ${deployment} && coder config-ssh`,
  useCLI: "Use Coder CLI",
  required: "Required",
  // W3
  newMachine: "New machine",
  yourWorkspaces: "Your workspaces",
  fromTemplate: "Make a workspace from a template",
  noWorkspaces: "You have no workspaces here yet. Make one from a template below.",
  reading: (deployment: string) => `Reading ${coderHost(deployment)}…`,
  more: "Show More",
  use: (name?: string) => (name ? `Use ${name}` : "Use Workspace"),
  makeWorkspace: "Make Workspace",
  /** Beside a disabled Use or Make Workspace (#10561): no project is selected; it goes to Projects to pull. */
  chooseProject: (anyPullable: boolean) => (anyPullable ? "Choose a project to pull" : "Add a project with a Git address"),
  back: "Back",
  tryAgain: "Try Again",
  openCoder: "Open Coder",
  empty: (deployment: string) => `You have no workspaces on ${coderHost(deployment)}, and your account cannot make one here. Make a workspace in Coder, or ask an admin to let you use a template.`,
  failedRead: (deployment: string, words: string) => `Failed: could not read your workspaces from ${coderHost(deployment)}. ${words}`,
  reconnectMoreRights: "Reconnect with More Rights…",
  name: "Name",
  nameHelp: "Reserved for this set-up, so a retry never makes a second workspace.",
  quotaOff: "Make Workspace is off until the quota is enough.",
  openInCoder: (name: string) => `Open ${name} in Coder`,
  comesBack: "Your new workspace shows under “Your workspaces” when Coder lists it.",
  projects: "The machine pulls the selected projects after Your set-up. Git uses the settings from setup.sh.",
  // W4
  setUp: "Set-up",
  closeNote: "You can close this. The machine shows in Machines when it joins.",
  cancelSetup: "Cancel Set-up",
  close: "Close",
  rerun: "Re-run",
  cancelTitle: (name: string) => `Stop setting up ${name}?`,
  cancelMessage: (name: string, deployment: string, made: boolean) => made
    ? `Dragon Rider stops after this step. ${name} stays on ${coderHost(deployment)} and uses quota while it runs. You can delete it in Coder.`
    : `Dragon Rider stops after this step. ${name} stays on ${coderHost(deployment)} as it was.`,
  stopAndKeep: (name: string) => `Stop and Keep ${name}`,
  stopLooking: "Stop Looking",
  continueSetup: "Continue Set-up",
  deleteInCoder: (name: string) => `Delete ${name} in Coder`,
  rerunNote: (name: string, made: boolean) => made
    ? `Re-run starts a new build of ${name}. It never makes a second workspace.` : `Re-run sets up ${name} again.`,
  looking: (name: string, deployment: string) => `Coder did not answer the create. Looking for ${name} on ${coderHost(deployment)}, so that no second workspace is made…`,
  rerunOff: (name: string) => `Re-run is off until Dragon Rider knows if ${name} was made.`,
  starting: "Asking Coder…",
  // W5
  ready: (name: string) => `${name} is ready.`,
  readyLine: "Agents can work on it now. Dragon Rider starts it again when a session needs it.",
  addAnother: "Add Another Workspace",
  done: "Done",
  showMachine: "Show Machine",
  // W6
  connectedChip: "Connected",
  reconnect: "Reconnect…",
};

/** The line under the deployment once the carrier read it. */
export function checkedLine(found: ProviderDiscovered): string {
  const version = found.version ? `✓ Coder ${found.version}` : "✓ Coder";
  return method(found, "oauth")?.available ? `${version} · sign-in with Coder is on for Dragon Rider` : version;
}

export function method(found: ProviderDiscovered, name: string): ProviderConnectMethod | undefined {
  return found.methods.find((m) => m.method === name);
}

/** What a refusal offers next. */
export type CoderFix = "signIn" | "checkAgain" | "token";

/** A refusal's words and its one fix, by the control plane's data.reason (#9829). */
export function coderRefusal(reason: string | undefined, words: string, deployment: string): { text: string; fix: CoderFix } {
  switch (reason) {
    case "denied": return { text: `Coder did not connect: you chose Deny on ${coderHost(deployment)}.`, fix: "signIn" };
    case "expired": return { text: "That sign-in or token took too long, or ended. Sign in again.", fix: "signIn" };
    case "unreachable": return { text: words, fix: "checkAgain" };
    case "scope_missing": return { text: words || "The token does not have the scopes Dragon Rider needs. Make one with the command below.", fix: "token" };
    case "disconnected": return { text: `${coderHost(deployment)} did not accept the key. Connect again.`, fix: "signIn" };
    default: return { text: words, fix: "signIn" };
  }
}

/** The steps an admin does, as Copy Steps for the Admin copies them. */
export function adminSteps(m: ProviderConnectMethod | undefined, deployment: string): string {
  const callback = m?.callback ?? "https://oauth.agentloops.dev/oauth/callback";
  const scopes = (m?.scopes ?? operateScopes).join(", ");
  return `1. Start Coder at ${deployment} with --oauth2-provider-enable.\n`
    + `2. Register the OAuth app “Dragon Rider” with the callback ${callback}, and give its client ID and secret to the person who connects; or turn on dynamic client registration.\n`
    + `3. Permit the scopes ${scopes} (and coder:workspaces.create, organization:read to make workspaces).`;
}

/** The token command, from discovery when it gave one. */
export function tokenCommand(m: ProviderConnectMethod | undefined, deployment: string, create: boolean): string {
  if (m?.command) return m.command;
  const scopes = (create ? createScopes : operateScopes).map((s) => `--scope ${s}`).join(" ");
  return `coder login ${deployment} && coder tokens create --name dragon-rider --lifetime 168h ${scopes}`;
}

/** "✓ Connected to coder.acme.dev as alex (Alex C)". */
export function connectedLine(coder: ProviderCoder): string {
  let who = coder.username ?? coder.userId;
  if (coder.name && coder.name !== who) who += ` (${coder.name})`;
  return `✓ Connected to ${coderHost(coder.deployment)} as ${who}`;
}

/** A workspace's second line: its state, its template, and whether it is out of date. */
export function workspaceLine(w: CoderWorkspace): string {
  const parts = [w.status ?? "unknown"];
  const template = w.templateDisplayName ?? w.templateName;
  if (template) parts.push(template);
  if (w.outdated) parts.push("outdated template version");
  return parts.join(" · ");
}

export function templateName(t: CoderTemplate): string { return t.displayName || t.name; }

/** Why the account cannot make workspaces, or undefined when it can or the reason is the quota. */
export function noCreate(access: CoderCreateAccess): string | undefined {
  if (access.allowed) return undefined;
  switch (access.reason) {
    case "quota": return undefined;
    case "no_organization": return "Your Coder account is in no organization, so it cannot make workspaces.";
    case "too_many_templates": return "Your organization has over 500 templates. Make the workspace in Coder, then choose it here.";
    case "templates_unread": return "Coder did not say which templates you may use, so they are not shown. Try again, or make the workspace in Coder, then choose it here.";
    default: return "Your connection cannot make workspaces. Its key has no coder:workspaces.create, or your organization lets you use no template.";
  }
}

/** The quota box: Coder gives quota credits, never a price. */
export function quota(access: CoderCreateAccess): { text: string; over: boolean } {
  const budget = access.quotaBudget ?? 0;
  if (budget <= 0) return { text: "This deployment has no quota. Your organization pays the cloud bill for the template’s machine; Coder gives no price in dollars.", over: false };
  const used = access.quotaConsumed ?? 0;
  if (access.reason === "quota" || used >= budget) {
    return { text: `Not enough quota. You use ${used} of your ${budget} credits. Stop or delete a workspace in Coder, use another template, or ask an admin for more.`, over: true };
  }
  return { text: `Quota: you use ${used} of your ${budget} credits now. Coder gives no price in dollars: your organization pays the cloud bill for the template’s machine.`, over: false };
}

/** Why New Machine cannot make this template's workspace, or undefined when it can. */
export function inCoderOnly(inputs: CoderTemplateInputs, template: string): string | undefined {
  const auth = inputs.externalAuth?.find((a) => !a.authenticated);
  if (auth) return `${template} needs your ${auth.displayName || auth.id} sign-in in Coder before it can make a workspace. Dragon Rider cannot do that step for you. Make the workspace in Coder, then choose it here.`;
  if (inputs.parameters.some((p) => p.required && !p.supported)) return `${template} has an input that New Machine cannot fill. Make the workspace in Coder, then choose it here.`;
  return undefined;
}

/** The operation waits for Coder's answer to its create: no Re-run until it is known. */
export function isLooking(op: CoderOperation): boolean {
  return op.state === "unknown" || op.state === "dispatched" || op.state === "reserved";
}

/** The operation stopped before a set-up began: refused, a name it did not make, or cancelled. */
export function stoppedLine(op: CoderOperation): string | undefined {
  switch (op.state) {
    case "failed": case "mismatch": return op.reason ?? "Coder refused the workspace.";
    case "cancelled": return `Set-up was cancelled. ${op.name} is kept in Coder.`;
    case "abandoned": return `Dragon Rider stopped looking for ${op.name}. Check Coder for it.`;
    default: return undefined;
  }
}

/** The workspace was made by this set-up (not one the person had). */
export function madeHere(op: CoderOperation): boolean { return op.choice === "template"; }

/** A set-up that has not ended, started in the last 6 hours: Set up shows it again. */
export function runs(op: CoderOperation, now = Date.now()): boolean {
  return isLooking(op) && op.cancelRequested !== true && now - fromWireDate(op.updatedAt).getTime() < 6 * 3600_000;
}

/** The card's chip for the connection's state. */
export function coderChip(coder: ProviderCoder, machineOffline: boolean): string {
  if (machineOffline) return "Offline";
  switch (coder.state) {
    case "connected": return coderWords.connectedChip;
    case "expired": case "disconnected": return "Disconnected";
    case "needs_permission": return "Needs you";
    case "carrier_offline": return "Offline";
    case "unreachable": return "Unreachable";
    default: return "Checking";
  }
}

export function methodWords(m: string): string {
  switch (m) {
    case "oauth": return "sign-in with Coder";
    case "token": return "scoped token";
    case "session": return "session token";
    case "cli": return "Coder CLI";
    default: return m;
  }
}

/** "coder.acme.dev · alex · scoped token, ends in 24 days". */
export function coderAccountLine(coder: ProviderCoder, now = new Date()): string {
  const parts = [coderHost(coder.deployment)];
  const user = coder.username ?? coder.name;
  if (user) parts.push(user);
  let how = methodWords(coder.method);
  if (coder.expiresAt != null) {
    const ends = fromWireDate(coder.expiresAt);
    const days = Math.floor((ends.getTime() - now.getTime()) / 86_400_000);
    how += ends <= now ? ", ended" : days < 1 ? ", ends today" : days === 1 ? ", ends tomorrow" : `, ends in ${days} days`;
  }
  parts.push(how);
  return parts.join(" · ");
}

/** The card's note for a state that needs the person. */
export function coderNote(coder: ProviderCoder, machine: string | undefined, machineOffline: boolean): string | undefined {
  const place = coderHost(coder.deployment);
  if (machineOffline || coder.state === "carrier_offline") {
    return `${machine ?? "The machine"} keeps the Coder connection and is offline. Workspaces cannot start or stop until it is back.`;
  }
  switch (coder.state) {
    case "expired": {
      const when = coder.expiresAt != null ? ` on ${fromWireDate(coder.expiresAt).toLocaleDateString([], { dateStyle: "medium" })}` : "";
      return `${place} did not accept the key: it ended${when}. Reconnect as ${coder.username ?? "you"} to start and stop its workspaces.`;
    }
    case "disconnected": return `${place} did not accept the key: it ended, or Coder revoked it. Reconnect as ${coder.username ?? "you"} to start and stop its workspaces.`;
    case "needs_permission": return "Coder does not let this connection make workspaces any more (no coder:workspaces.create, or your template access was removed). Start and stop still work.";
    case "unreachable": return `${machine ?? "The machine"} cannot reach ${place}. The last list stays.`;
    default: return undefined;
  }
}

/** Remove's note for a guided Coder provider. */
export function coderRemoveNote(coder: ProviderCoder, machine: string | undefined): string {
  return `Dragon Rider revokes its key on ${coderHost(coder.deployment)} and forgets it on ${machine ?? "its machine"}. The workspaces stay on Coder; Dragon Rider deletes no workspace. If Coder does not answer, revoke the key in Coder.`;
}

/** The provider's name: Coder and the deployment's host. */
export function coderProviderName(deployment: string): string { return `Coder ${coderHost(deployment)}`; }

/** A workspace's page in Coder, `/@owner/name`. */
export function workspacePage(deployment: string, owner: string | undefined, name: string): string {
  return owner ? `${deployment}/@${owner}/${name}` : `${deployment}/workspaces`;
}

/** A guided Coder provider: one with a Coder connection. */
export function isGuidedCoder(provider: ProviderSummary): boolean {
  return !!provider.coder && provider.preset === coderPreset;
}

/** The guided Coder providers New Machine can make machines from, as the window's makers (#7801). */
export function coderMakers(providers: readonly ProviderSummary[]): ProviderSummary[] {
  return providers.filter((p) => isGuidedCoder(p) && p.mayUse !== false && !p.machineOffline && !p.capabilities.includes("create"));
}

/**
 * The guided Coder provider a New Machine ask opens at Choose a machine, or undefined for the
 * plain New Machine sheet: the asked provider, else the default of the providers that make machines.
 */
export function guidedCoderAsk(providers: readonly ProviderSummary[], asked: string | undefined): string | undefined {
  const guided = coderMakers(providers);
  if (asked) return guided.some((p) => p.id === asked) ? asked : undefined;
  const plain = providers.filter((p) => p.capabilities.includes("create") && p.mayUse !== false);
  const chosen = [...plain, ...guided].find((p) => p.default) ?? (plain.length ? undefined : guided[0]);
  return chosen && guided.includes(chosen) ? chosen.id : undefined;
}

/** A new set-up operation's ID (#9830): letters, digits, - and _. */
export function newOperation(): string { return `op-${crypto.randomUUID()}`; }
