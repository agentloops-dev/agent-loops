// The guided Google Compute Engine set-up on the web (#7803; specs/7796-gce-guided-setup W-G1–W-G4),
// as the window's GoogleSetupWords.swift (#7800): the words of Connect, Choose a project and a
// machine, and Set up, and of the provider's card, with the small choices behind them. The carrier
// keeps every credential: a service account key or a credential configuration file passes once
// through providers/add, and the page keeps none. The page offers it when the control plane has
// providers.google/3.
import type {
  ProviderConnectMethod, ProviderCredential, ProviderDiscovered, ProviderGoogleCheck, ProviderGoogleProject, ProviderSummary,
} from "../protocol/generated";

export const googlePreset = "gcp-compute-api";
export const defaultZone = "us-central1-a";
export const defaultUser = "agents";

/** The secrets the carrier keeps for each way (spec §3.2). */
export const keySecret = "GOOGLE_SERVICE_ACCOUNT_KEY";
export const configSecret = "GOOGLE_CREDENTIAL_CONFIG";

/** The Google Cloud console: every page this set-up links to is under it, opened in a new tab, never fetched. */
export const consoleHome = "https://console.cloud.google.com/";

/** The ways to connect, in the order to offer them (spec §2). */
export type GoogleWay = "attached" | "oauth" | "federation" | "serviceAccountKey";

export const wayTitles: Record<GoogleWay, string> = {
  attached: "Use This Machine’s Identity",
  oauth: "Connect Google…",
  federation: "Credential configuration file",
  serviceAccountKey: "Service account key",
};

export const googleWords = {
  steps: ["Connect", "Choose a machine", "Set up"] as const,
  title: "Google Compute Engine VMs",
  // W1: its row in Add a Provider.
  rowSummary: "Make VMs in your Google Cloud project, with the progress of each set-up.",
  // W-G1 Connect
  intro: "Dragon Rider makes VMs in your Google Cloud project, and starts and stops them. It turns on no API and changes no role or firewall.",
  howItWorks: "How it works",
  keeps: "Keeps the connection",
  keepsHelp: "This machine keeps the Google credential and calls Compute Engine. The control plane keeps none.",
  noMachine: "Add a machine first. One of your machines keeps the Google connection and calls Compute Engine.",
  project: "Project",
  projectPrompt: "my-agents-project",
  projectHelp: "The ID of the Google Cloud project for the VMs. You can choose another in the next step.",
  zone: "Zone",
  zoneHelp: "The zone for new VMs. You can choose another for each VM.",
  anotherWay: "Use another way (credential file, service account key)",
  oauthLine: "A new window opens Google: choose the account and Allow. Dragon Rider asks for Compute Engine and the list of your projects only.",
  unverified: "Google shows a warning because Dragon Rider is not verified yet. A service account key works with no warning.",
  keyLine: "A service account’s JSON key. The machine that keeps the connection keeps it; this page forgets it.",
  keyRole: "The service account needs Compute Instance Admin (v1) on the project.",
  configLine: "An external_account file from workload identity federation. It holds no secret; the machine that keeps the connection keeps it.",
  chooseKey: "Choose Key File…",
  chooseConfig: "Choose File…",
  connect: "Connect",
  none: "None",
  notKey: "That file is not a service account’s JSON key.",
  notConfig: "That file is not a credential configuration file (an external_account JSON file).",
  useIt: "Use It",
  waiting: "Waiting for Google…",
  waitingHelp: "Finish in the Google window. Cancel to stop.",
  openAgain: "Open the Page Again",
  popupBlocked: "The browser did not open Google’s page. Let this page open windows, then Connect Google… again.",
  asking: (machine: string | undefined) => `Asking ${machine ?? "the machine"} how it can connect…`,
  // W-G2 Choose a project and a machine
  newMachine: "New machine",
  projectPicker: "Project",
  typeProject: "Type a project ID",
  moreProjects: "Show more projects",
  morePast200: "Google has more than 200 projects for this account. Type the project’s ID.",
  noProjects: "Google lists no project for this connection. Type the project’s ID.",
  changeProject: "Use This Project",
  checking: "Checking the project…",
  readingOptions: "Reading the zones and machine types…",
  machine: "Machine",
  name: "Name",
  moreOptions: "More options (image, disk size)",
  image: "Image",
  disk: "Disk (GB)",
  make: "Make VM",
  tryAgain: "Try Again",
  checkAgain: "Check Again",
  copyForAdmin: "Copy Message for Admin",
  reconnect: "Reconnect…",
  createUnproven: "Making a VM is checked when you make the first one.",
  // W-G4 Set up
  setUp: "Set-up",
  starting: "Asking Google…",
  readyLine: "It is in Machines. Agents can work on it now.",
  closeNote: "You can close this: the set-up goes on, and the provider’s card shows it.",
  rerun: "Re-run",
  done: "Done",
  close: "Close",
  showMachine: "Show Machine",
  addAnother: "Make Another VM",
  copy: "Copy",
  openVM: "Open in Google Cloud",
  // W6 The card
  connectedChip: "Connected",
  disconnected: "Google stopped the connection. Reconnect to start and stop its VMs.",
};

export function wayOf(method: string | undefined): GoogleWay | undefined {
  return method === "attached" || method === "oauth" || method === "federation" || method === "serviceAccountKey" ? method : undefined;
}

/** A way the carrier's discovery named. */
export function found(discovered: ProviderDiscovered | undefined, way: GoogleWay): ProviderConnectMethod | undefined {
  return discovered?.methods.find((m) => m.method === way);
}

export function attachedLine(method: ProviderConnectMethod, machine: string | undefined): string {
  const who = method.account ? ` (${method.account})` : "";
  return `${machine ?? "This machine"} is a Compute Engine VM: it uses its own service account${who}, with no key.`;
}

/** The ways a carrier offers, in order: attached first when the carrier found it. */
export function ways(discovered: ProviderDiscovered | undefined): GoogleWay[] {
  return [...(found(discovered, "attached") ? ["attached" as const] : []), "oauth", "federation", "serviceAccountKey"];
}

/** The way to choose first: the attached identity when it works, else Google sign-in. */
export function firstWay(discovered: ProviderDiscovered | undefined): GoogleWay {
  return found(discovered, "attached")?.available === true ? "attached" : "oauth";
}

/** A project ID as Google takes it: 6 to 30 lower-case letters, digits and dashes, from a letter. */
export function projectID(typed: string): string | undefined {
  const id = typed.trim();
  return /^[a-z][a-z0-9-]{4,28}[a-z0-9]$/.test(id) ? id : undefined;
}

/** A zone's name: lower-case letters, digits and dashes. */
export function zoneName(typed: string): string | undefined {
  const zone = typed.trim();
  return /^[a-z0-9-]+$/.test(zone) ? zone : undefined;
}

function parse(text: string): Record<string, unknown> | undefined {
  try {
    const value: unknown = JSON.parse(text);
    return value && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : undefined;
  } catch {
    return undefined;
  }
}

/** A service account key's email and project, or undefined when the JSON is not a key. */
export function keyFile(text: string): { account: string; project?: string } | undefined {
  const o = parse(text);
  if (!o || o.type !== "service_account" || typeof o.client_email !== "string" || typeof o.private_key !== "string") return undefined;
  return typeof o.project_id === "string" ? { account: o.client_email, project: o.project_id } : { account: o.client_email };
}

/** A credential configuration file's audience (its pool and provider), or undefined when the JSON is not an external_account file. */
export function configFile(text: string): string | undefined {
  const o = parse(text);
  if (!o || o.type !== "external_account") return undefined;
  const audience = typeof o.audience === "string" ? o.audience : "";
  const at = audience.indexOf("workloadIdentityPools/");
  if (at >= 0) return audience.slice(at + "workloadIdentityPools/".length);
  return audience || "external_account";
}

/** The new provider's commands (spec §3.1): its project, zone and way. Its label is the control plane's default. */
export function googleCommands(project: string, zone: string, way: GoogleWay): Record<string, string> {
  return { preset: googlePreset, project, zone, user: defaultUser, credential: way };
}

export function googleProviderName(project: string): string { return `Google Cloud ${project}`; }

/** What a refused Connect says (spec §6). */
export function googleRefusal(reason: string | undefined, said: string): string {
  switch (reason) {
    case "denied": return "Google did not connect: you chose Cancel or Deny.";
    case "expired": return "That sign-in took too long, or was started somewhere else. Connect again.";
    case "scope_missing": return "Google gave Dragon Rider less than it needs. Connect again, and keep each permission it asks for.";
    case "disconnected": return googleWords.disconnected;
    default: return said;
  }
}

// W-G2 Choose a project and a machine.

export function connectedAs(credential: ProviderCredential | undefined): string {
  if (!credential) return "✓ Connected";
  const how = credential.method === "attached" ? " with the machine’s identity"
    : credential.method === "federation" ? " with workload identity federation"
    : credential.method === "serviceAccountKey" ? " with a service account key" : "";
  return `✓ Connected as ${credential.account ?? "your Google account"}${how}`;
}

/** A project's line in the picker: "My project (my-project)". */
export function projectTitle(project: ProviderGoogleProject): string {
  return project.name && project.name !== project.id ? `${project.name} (${project.id})` : project.id;
}

/** The check's ticks when the project can be used. */
export function checkLine(check: ProviderGoogleCheck): string {
  const parts: string[] = [];
  if (check.computeOn !== false) parts.push("✓ Compute Engine is on");
  if (check.canList !== false) parts.push(check.createProven ? "✓ you can make VMs" : "✓ you can list VMs");
  return parts.join(" · ");
}

export function usable(check: ProviderGoogleCheck | undefined): boolean { return check?.state === "connected"; }

/** What a check that needs someone says (W-G3), with Google's own reason when it gave one. */
export function problem(check: ProviderGoogleCheck): string {
  const said = check.reason ? ` ${check.reason}` : "";
  switch (check.state) {
    case "api_disabled": return `Compute Engine is not turned on in “${check.project}”.`;
    case "permission_denied": {
      const missing = check.permission ? ` Google says it needs ${check.permission}.` : "";
      return `You can see “${check.project}” but cannot make VMs. Ask an admin for the role “Compute Instance Admin (v1)”.${missing}`;
    }
    case "billing_disabled": return `“${check.project}” has no billing account.`;
    case "not_found": return `Google finds no project “${check.project}” for this connection.`;
    case "scope_missing": return `This connection cannot use Compute Engine. Reconnect, and keep each permission Google asks for.${said}`;
    case "disconnected": return googleWords.disconnected;
    default: return check.reason ?? `Google refused “${check.project}”.`;
  }
}

/** The button to the console page for a check's action. */
export function pageButton(check: ProviderGoogleCheck): string {
  switch (check.state) {
    case "api_disabled": return "Turn It On in Google Cloud";
    case "billing_disabled": return "Open Billing";
    case "permission_denied": return "Open IAM";
    default: return "Open Google Cloud";
  }
}

/** Reconnect fixes it; Check Again does not. */
export function needsReconnect(state: string | undefined): boolean { return state === "disconnected" || state === "scope_missing"; }

/** Copy Message for Admin is for a state an admin fixes. */
export function adminFixes(state: string): boolean { return state === "permission_denied" || state === "api_disabled" || state === "billing_disabled"; }

/** A page the check names, when it is Google Cloud's console; nothing else opens from here. */
export function consolePage(page: string | undefined): string | undefined {
  return page?.startsWith(consoleHome) ? page : undefined;
}

/** Copy Message for Admin (spec §7): plain text that names the project, the roles and the API. */
export function adminMessage(check: ProviderGoogleCheck, account: string | undefined): string {
  if (check.message) return check.message;
  const who = account ?? "My account";
  switch (check.state) {
    case "api_disabled":
      return `Please turn on the Compute Engine API in the Google Cloud project ${check.project}: ${consoleHome}apis/library/compute.googleapis.com?project=${check.project}`;
    case "billing_disabled":
      return `Please link a billing account to the Google Cloud project ${check.project}, so that ${who} can make Compute Engine VMs.`;
    default: {
      const permission = check.permission ? ` (Google says it needs ${check.permission})` : "";
      return `Please give ${who} the role Compute Instance Admin (v1) on the Google Cloud project ${check.project}${permission}, so that it can make Compute Engine VMs for agents.`;
    }
  }
}

type Field = Record<string, unknown> | undefined;

function record(value: unknown): Record<string, unknown> | undefined {
  return value && typeof value === "object" && !Array.isArray(value) ? value as Record<string, unknown> : undefined;
}

/** One field of the New Machine options' schema. */
export function optionField(schema: unknown, key: string): Field { return record(record(record(schema)?.properties)?.[key]); }

/** A field's choices, from its enum. */
export function optionChoices(field: Field): string[] {
  return Array.isArray(field?.enum) ? field.enum.filter((v): v is string => typeof v === "string") : [];
}

/** A value's title from the options, else the value. */
export function optionTitle(value: string, field: Field): string {
  const title = record(field?.["x-titles"])?.[value];
  return typeof title === "string" ? title : value;
}

function costOf(type: string, field: Field): string | undefined {
  const cost = record(field?.["x-costs"])?.[type];
  return typeof cost === "string" ? cost : undefined;
}

/** A machine type's line: its title and "about $N/month" when the build's table has it. */
export function machineTitle(value: string, field: Field): string {
  const cost = costOf(value, field);
  return cost ? `${optionTitle(value, field)} · ${cost}` : optionTitle(value, field);
}

/** A machine type is in the zone, by the options' x-sizes; true when they do not say. */
export function offered(type: string, zone: string, field: Field): boolean {
  const zones = record(record(field?.["x-sizes"])?.[type])?.zones;
  return Array.isArray(zones) ? zones.includes(zone) : true;
}

/** The cost line under the form: what Google charges while the VM runs and while its disk exists. */
export function costLine(type: string, field: Field): string {
  const cost = costOf(type, field);
  const dated = typeof field?.["x-prices"] === "string" ? ` ${field["x-prices"]}` : "";
  if (!cost) {
    return `Google charges for the VM while it runs, and for its disk while it exists. Delete it to stop. The build has no price for ${type}: Google bills the exact amount.`;
  }
  return `Google charges ${cost} while the VM runs, and for its disk while it exists. Delete it to stop. Google bills the exact amount.${dated}`;
}

/** The next free name: agents-1, agents-2, … past the provider's VMs. */
export function nextName(taken: readonly string[]): string {
  const names = new Set(taken);
  let n = 1;
  while (names.has(`agents-${n}`)) n += 1;
  return `agents-${n}`;
}

/** A VM name as Compute Engine takes it: from a letter, lower-case letters, digits and dashes, at most 63. */
export function vmName(typed: string): string | undefined {
  const name = typed.trim();
  return /^[a-z](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(name) ? name : undefined;
}

// W-G4 Set up.

export function readyTitle(name: string): string { return `${name} is ready for agents.`; }

export function failedNote(name: string): string {
  return `Re-run sets up ${name} again on the same VM. Delete it in Google Cloud to stop paying for it.`;
}

/** The VM's page in the Google Cloud console. */
export function vmPage(project: string, zone: string, name: string): string {
  return `${consoleHome}compute/instancesDetail/zones/${zone}/instances/${name}?project=${project}`;
}

/** The firewall command a closed port 22 gives (spec §4), out of a set-up step's line. */
export function firewallCommand(line: string): string | undefined {
  const at = line.indexOf("gcloud compute firewall-rules create");
  if (at < 0) return undefined;
  const command = line.slice(at).split(/[\n`]/)[0]!;
  return command.replace(/^[ .]+|[ .]+$/g, "");
}

// W6 The card.

/** A guided Google provider: a gcp-compute-api one with a credential. */
export function isGuidedGoogle(provider: ProviderSummary): boolean { return provider.preset === googlePreset && !!provider.credential; }

export function googleChip(credential: ProviderCredential, machineOffline: boolean): string {
  if (machineOffline) return "Offline";
  switch (credential.state) {
    case "connected": return googleWords.connectedChip;
    case "disconnected": return "Disconnected";
    default: return "Needs you";
  }
}

/** "alex@example.com · service account key" */
export function googleAccountLine(credential: ProviderCredential): string {
  const how = credential.method === "oauth" ? "Google sign-in" : credential.method === "attached" ? "the machine’s identity"
    : credential.method === "federation" ? "workload identity federation" : "service account key";
  return credential.account ? `${credential.account} · ${how}` : how;
}

/** What a state that needs the person says on the card, or undefined when it is connected. */
export function googleNote(credential: ProviderCredential, machine: string | undefined, machineOffline: boolean): string | undefined {
  if (machineOffline) return `${machine ?? "The machine"} keeps the Google connection and is offline. VMs cannot start or stop until it is back.`;
  switch (credential.state) {
    case "disconnected": return googleWords.disconnected;
    case "scope_missing": return "This connection cannot use Compute Engine. Reconnect, and keep each permission Google asks for.";
    case "api_disabled": return "Compute Engine is not turned on in the project. Turn it on, then New Machine… checks again.";
    case "permission_denied": return "Google refused a call: the account needs Compute Instance Admin (v1) on the project.";
    case "billing_disabled": return "The project has no billing account, so Google makes no VM.";
    default: return undefined;
  }
}

/** "1 VM setting up": a set-up in progress shows on the card after Close (W6). */
export function vmsSettingUp(provider: ProviderSummary): string | undefined {
  const making = provider.workspaces.filter((w) => w.joining === true).length;
  if (!making) return undefined;
  return making === 1 ? "1 VM setting up" : `${making} VMs setting up`;
}

/** Remove's note: the grant is revoked for a sign-in; the VMs stay. */
export function googleRemoveNote(credential: ProviderCredential, machine: string | undefined): string {
  const forget = `Dragon Rider forgets the connection on ${machine ?? "its machine"}. Its VMs stay: delete them in Google Cloud to stop paying for them.`;
  if (credential.method !== "oauth") return forget;
  return `${forget} The Google sign-in is revoked; if that fails, remove Dragon Rider under Google Account ▸ Security ▸ Third-party access.`;
}

/** The guided Google providers New Machine opens at Choose a machine (#7800), on a control plane with providers.google/3. */
export function googleMakers(providers: readonly ProviderSummary[]): ProviderSummary[] {
  return providers.filter((p) => isGuidedGoogle(p) && p.mayUse !== false && p.capabilities.includes("create"));
}
