// The control plane's machine providers as this page holds them (#1808), as the window's
// ControlSettingsModel: listed when Settings opens, kept by control/providersChanged, and each
// change sent to the control plane. Secrets pass through in a request and are not kept here.
import { signal } from "@preact/signals";
import type { CoderCancel, CoderOperation, ControlMachine, Group, MachineCancelSetup, MachineInstall, MachineRef, MachineSetupRetryRequest,
  MachineSetupRetryResult, ProviderAWSAttempt, ProviderAWSConnectCancel, ProviderAWSConnectCheck, ProviderAWSConnectStart, ProviderAWSInstances,
  ProviderAWSInstancesRequest, ProviderAdd, ProviderCreate, ProviderCreated, ProviderDiscover,
  ProviderDiscovered, ProviderID, ProviderOAuthFinish, ProviderOAuthStart, ProviderOAuthStarted, ProviderOptions, ProviderRequest, ProviderStage, ProviderStaged,
  ProviderSummary, WarmPool, WarmPoolClaim, WarmPoolClaimed, WarmPoolSet } from "../protocol/generated";
import { Failure } from "../protocol/generated";
import type { Caller } from "../protocol/methods";
import { CallFailed, LinkDown } from "../wire/link";
import { describe, methodNotFound } from "./errors";
import { providerWords } from "./machineProviders";
import { formFields } from "./machineFromRepository";
import { hourly } from "./warmPools";

/** A Stop that agents at work hold back: what to ask before stopping anyway (US4 AS4). */
export interface StopAsk {
  host: string;
  question: string;
}

/** What Link to Machine… came to: linked, a host key to look at first, or why not. */
export type LinkOutcome = { linked: true } | { needsTrust: string } | { failed: string };

/** What Add as Machine… came to: installed under a name, a host key to look at first, or why not. */
export type InstallOutcome = { added: string } | { needsTrust: string } | { failed: string };

/** What Update… came to (#4122): updated, a host key to look at first, or why not. */
export type UpdateOutcome = { updated: string } | { needsTrust: string } | { failed: string };

/** Why an OAuth connection did not start or finish (#6074): the words, and data.reason. */
export interface OAuthRefusal { refused: string; reason?: string }

function oauthRefusal(error: unknown): OAuthRefusal {
  const reason = error instanceof CallFailed ? (error.data as { reason?: unknown } | undefined)?.reason : undefined;
  return typeof reason === "string" ? { refused: describe(error), reason } : { refused: describe(error) };
}

export class Providers {
  /** As last listed; null before the first list. */
  readonly list = signal<ProviderSummary[] | null>(null);
  /** Why there are none to show: a list that failed. */
  readonly problem = signal<string | null>(null);
  /** Why this control plane runs no providers, in its own words (several copies, or no folder for their secrets, #3113). */
  readonly off = signal<string | null>(null);
  /** The groups providers are given to (#1761): every one for an admin, a member's own. Empty from a control plane before groups. */
  readonly groups = signal<Group[]>([]);
  /** The person's warm pools (#5354), as the control plane last listed them, and when (ms). */
  readonly pools = signal<WarmPool[]>([]);
  readonly poolsReadAt = signal<number | null>(null);
  /** False on a control plane before warm pools: Warm Pools and Start from are not drawn. */
  readonly poolsHere = signal(true);
  /** Each provider's price an hour by size, from its New Machine form, for a pool's cost. */
  readonly poolPrices = signal<Record<string, Record<string, number>>>({});

  constructor(private readonly caller: Caller) {}

  /** `control/providersChanged`. */
  take(params: unknown): void {
    const providers = (params as { providers?: ProviderSummary[] } | null)?.providers;
    if (Array.isArray(providers)) {
      this.list.value = providers;
      // A pool made since the last read names its machines, which the Machines group leaves out (#5354).
      void this.loadPools();
    }
  }

  /** Lists them, and asks every provider to list again (FR-004), as the page opens. */
  async load(): Promise<void> {
    try {
      this.list.value = (await this.caller.call("providers/list", {})).providers;
      this.problem.value = null;
      this.off.value = null;
      await this.loadGroups();
      void this.loadPools();
    } catch (error) {
      this.list.value = [];
      if (error instanceof CallFailed && error.code === Failure.providersNeedOneCopy) this.off.value = error.message || providerWords.off;
      else this.problem.value = describe(error);
      return;
    }
    await this.refresh();
  }

  /** List Again: one provider, or every one. The new list comes as control/providersChanged. */
  async refresh(id?: string): Promise<void> {
    await this.caller.call("providers/refresh", id ? { id: id as ProviderID } : {}).catch(() => undefined);
  }

  /** Add or Save. Answers null, or why the control plane refused it, to say in the sheet. */
  async save(request: ProviderAdd): Promise<string | null> {
    try {
      const saved = await this.caller.call(request.id ? "providers/update" : "providers/add", request);
      const list = this.list.value ?? [];
      this.list.value = list.some((p) => p.id === saved.id) ? list.map((p) => (p.id === saved.id ? saved : p)) : [...list, saved];
      return null;
    } catch (error) {
      return describe(error);
    }
  }

  /** providers/oauthStart (#6074): the consent page to open, on the machine that keeps it, or why not with data.reason. */
  async oauthStart(request: ProviderOAuthStart): Promise<ProviderOAuthStarted | OAuthRefusal> {
    try {
      return await this.caller.call("providers/oauthStart", request);
    } catch (error) {
      return oauthRefusal(error);
    }
  }

  /** providers/oauthFinish (#6074): the provider, added or connected again, or why not with data.reason. */
  async oauthFinish(request: ProviderOAuthFinish): Promise<ProviderSummary | OAuthRefusal> {
    try {
      const saved = await this.caller.call("providers/oauthFinish", request);
      const list = this.list.value ?? [];
      this.list.value = list.some((p) => p.id === saved.id) ? list.map((p) => (p.id === saved.id ? saved : p)) : [...list, saved];
      return saved;
    } catch (error) {
      return oauthRefusal(error);
    }
  }

  // The guided Coder set-up (#7805), as the window's ControlSettingsModel (#7801).

  /** providers/discover (#9829): the carrier reads a deployment's ways to connect. */
  async coderDiscover(request: ProviderDiscover): Promise<ProviderDiscovered | OAuthRefusal> {
    try {
      return await this.caller.call("providers/discover", request);
    } catch (error) {
      return oauthRefusal(error);
    }
  }

  /**
   * providers/stage, then providers/add or providers/update naming it (#9829): the carrier checks
   * the token and keeps it; this page holds it no longer than this call. Answers the provider's ID.
   */
  async coderConnect(request: ProviderStage, name: string): Promise<{ id: string | undefined } | OAuthRefusal> {
    let staged: ProviderStaged;
    try {
      staged = await this.caller.call("providers/stage", request);
    } catch (error) {
      return oauthRefusal(error);
    }
    const before = new Set((this.list.peek() ?? []).map((p) => p.id));
    const add: ProviderAdd = { name, kind: "commands", machine: staged.machine, staged: staged.staged, ...(request.id ? { id: request.id } : {}) };
    try {
      const saved = await this.caller.call(request.id ? "providers/update" : "providers/add", add);
      const list = this.list.peek() ?? [];
      this.list.value = list.some((p) => p.id === saved.id) ? list.map((p) => (p.id === saved.id ? saved : p)) : [...list, saved];
      return { id: request.id ?? (before.has(saved.id) ? undefined : saved.id) };
    } catch (error) {
      return oauthRefusal(error);
    }
  }

  /** The last first page of each guided Coder provider's choices: Choose a machine shows it at once and reads again. */
  readonly coderOptionsCache = new Map<string, ProviderOptions>();

  /** providers/options for a guided Coder provider (#9830): a page of workspaces, the templates, or a template's inputs. */
  async coderOptions(request: ProviderRequest): Promise<ProviderOptions | OAuthRefusal> {
    try {
      const options = await this.caller.call("providers/options", request);
      if (!options.coder) return { refused: "This control plane cannot set up Coder workspaces yet: update it first." };
      if (request.id && !request.cursor && !request.templateCursor && !request.template) this.coderOptionsCache.set(request.id, options);
      return options;
    } catch (error) {
      return oauthRefusal(error);
    }
  }

  /** providers/create with a Coder choice and the operation's ID; Re-run sends the same. */
  async coderCreate(request: ProviderCreate): Promise<ProviderCreated | OAuthRefusal> {
    try {
      return await this.caller.call("providers/create", request);
    } catch (error) {
      return oauthRefusal(error);
    }
  }

  /** providers/cancelCreate (#9830): the workspace is kept; `abandon` gives up an unknown outcome. */
  async coderCancel(request: CoderCancel): Promise<CoderOperation | OAuthRefusal> {
    try {
      return await this.caller.call("providers/cancelCreate", request);
    } catch (error) {
      return oauthRefusal(error);
    }
  }

  // The guided AWS EC2 set-up (#7804), as the window's ControlSettingsModel (#7802).

  /** The region catalogue for Connect, from the control plane's build (no AWS call). */
  async awsRegions(): Promise<string[]> {
    try {
      return (await this.caller.call("providers/options", { preset: "aws-ec2-api" })).aws?.regions ?? [];
    } catch {
      return [];
    }
  }

  /** providers/awsConnectStart (#9950): the attempt and the admin's steps; no AWS call. */
  async awsConnectStart(request: ProviderAWSConnectStart): Promise<ProviderAWSAttempt | OAuthRefusal> {
    try {
      return await this.caller.call("providers/awsConnectStart", request);
    } catch (error) {
      return oauthRefusal(error);
    }
  }

  /** providers/awsConnectCheck (#9950): the carrier checks; a pass commits the provider. An IAM user's key passes once. */
  async awsConnectCheck(request: ProviderAWSConnectCheck): Promise<ProviderAWSAttempt | OAuthRefusal> {
    try {
      const attempt = await this.caller.call("providers/awsConnectCheck", request);
      if (attempt.state === "validated") await this.load();
      return attempt;
    } catch (error) {
      return oauthRefusal(error);
    }
  }

  /** providers/awsConnectCancel (#9950): Change… fences the attempt. */
  async awsConnectCancel(request: ProviderAWSConnectCancel): Promise<void> {
    await this.caller.call("providers/awsConnectCancel", request).catch(() => undefined);
  }

  /** The last first page of each guided AWS provider's instances: Choose a machine shows it at once while it reads again. */
  readonly awsInstancesCache = new Map<string, ProviderAWSInstances>();

  /** providers/awsInstances (#9951): one page, read by the carrier. A page AWS did not give is not kept. */
  async awsInstances(request: ProviderAWSInstancesRequest): Promise<ProviderAWSInstances | OAuthRefusal> {
    try {
      const page = await this.caller.call("providers/awsInstances", request);
      // An older generation's page never replaces a newer one.
      if (!page.reason && !request.cursor && (this.awsInstancesCache.get(request.id)?.generation ?? 0) <= page.generation) {
        this.awsInstancesCache.set(request.id, page);
      }
      return page;
    } catch (error) {
      return oauthRefusal(error);
    }
  }

  /** machines/install for a guided EC2 instance (#9952): the machine it makes and its set-up. */
  async awsInstall(request: MachineInstall): Promise<MachineSetupRetryResult | OAuthRefusal> {
    try {
      const made = await this.caller.call("machines/install", request) as MachineSetupRetryResult;
      await this.load();
      return made;
    } catch (error) {
      return oauthRefusal(error);
    }
  }

  /** machines/retrySetup for a guided EC2 set-up (#9952): Re-run, or Trust and Go On. */
  async awsRetry(request: MachineSetupRetryRequest): Promise<MachineSetupRetryResult | OAuthRefusal> {
    try {
      const answer = await this.caller.call("machines/retrySetup", request);
      await this.load();
      return answer;
    } catch (error) {
      return oauthRefusal(error);
    }
  }

  /** machines/cancelSetup (#9952): the instance stays as it is. */
  async awsCancelSetup(request: MachineCancelSetup): Promise<MachineSetupRetryResult | OAuthRefusal> {
    try {
      const answer = await this.caller.call("machines/cancelSetup", request);
      await this.load();
      return answer;
    } catch (error) {
      return oauthRefusal(error);
    }
  }

  // The guided Google Compute Engine set-up (#7803), as the window's ControlSettingsModel (#7800).

  /** providers/discover for gcp-compute-api (#9932): the carrier's ways to connect Google. */
  async googleDiscover(machine: string | undefined): Promise<ProviderDiscovered | OAuthRefusal> {
    try {
      return await this.caller.call("providers/discover", { preset: "gcp-compute-api", ...(machine ? { machine: machine as MachineRef } : {}) });
    } catch (error) {
      return oauthRefusal(error);
    }
  }

  /** providers/discover with a provider and a read (#10602): one page of its projects, or its project check, read on its carrier. */
  async googleRead(provider: string, read: "projects" | "check", cursor?: string): Promise<ProviderDiscovered | OAuthRefusal> {
    try {
      return await this.caller.call("providers/discover", { preset: "gcp-compute-api", provider: provider as ProviderID, read, ...(cursor ? { cursor } : {}) });
    } catch (error) {
      return oauthRefusal(error);
    }
  }

  /**
   * providers/add or providers/update for a Google provider: a key or a file passes once to the
   * carrier, and this page holds it no longer than this call. The provider's ID, or the refusal
   * with its reason (`exists`, spec §6).
   */
  async googleSave(request: ProviderAdd): Promise<{ id: string } | OAuthRefusal> {
    try {
      const saved = await this.caller.call(request.id ? "providers/update" : "providers/add", request);
      const list = this.list.peek() ?? [];
      this.list.value = list.some((p) => p.id === saved.id) ? list.map((p) => (p.id === saved.id ? saved : p)) : [...list, saved];
      return { id: saved.id };
    } catch (error) {
      return oauthRefusal(error);
    }
  }

  /** The last New Machine options of each guided Google provider: Choose a machine shows them at once while it reads again. */
  readonly googleOptionsCache = new Map<string, ProviderOptions>();

  /** providers/options for a guided Google provider (#9933): the zones and machine types. */
  async googleOptions(provider: string): Promise<ProviderOptions | OAuthRefusal> {
    try {
      const options = await this.caller.call("providers/options", { id: provider as ProviderID });
      this.googleOptionsCache.set(provider, options);
      return options;
    } catch (error) {
      return oauthRefusal(error);
    }
  }

  /** providers/create for a guided Google provider (#9933): the same name and zone again is Re-run on the same VM (#9934), never a second VM. */
  async googleCreate(request: ProviderCreate): Promise<ProviderCreated | OAuthRefusal> {
    try {
      const made = await this.caller.call("providers/create", request);
      await this.load();
      return made;
    } catch (error) {
      return oauthRefusal(error);
    }
  }

  /** `groups/list`, again on each control/groupsChanged (#1761). */
  async loadGroups(): Promise<void> {
    this.groups.value = (await this.caller.call("groups/list", {}).catch(() => null))?.groups ?? [];
  }

  /** Gives a provider to a group, or with none to the admins alone (#1761). */
  async setGroup(provider: string, group: string | null): Promise<string | null> {
    try {
      await this.caller.call("providers/setGroup", group ? { provider: provider as ProviderID, group } : { provider: provider as ProviderID });
      return null;
    } catch (error) {
      return describe(error);
    }
  }

  /** Make Default (#3979): New Machine uses this provider, until a machine is made on another. The new list comes as control/providersChanged. */
  async makeDefault(id: string): Promise<string | null> {
    try {
      await this.caller.call("providers/makeDefault", { id: id as ProviderID });
      this.list.value = (this.list.value ?? []).map((p) => ({ ...p, default: p.id === id }));
      return null;
    } catch (error) {
      return describe(error);
    }
  }

  async remove(id: string): Promise<string | null> {
    try {
      await this.caller.call("providers/remove", { id: id as ProviderID });
      this.list.value = (this.list.value ?? []).filter((p) => p.id !== id);
      return null;
    } catch (error) {
      return describe(error);
    }
  }

  /** Delete on a failed make's row (#6078): the row goes; the provider made nothing, so it deletes nothing. */
  async deleteFailed(provider: string, workspace: string): Promise<string | null> {
    try {
      await this.caller.call("providers/deleteWorkspace", { id: provider as ProviderID, workspace });
      this.list.value = (this.list.value ?? []).map((p) =>
        p.id === provider ? { ...p, workspaces: p.workspaces.filter((w) => w.id !== workspace) } : p);
      return null;
    } catch (error) {
      return describe(error);
    }
  }

  /**
   * Link to Machine: `host` runs on `workspace` of `provider`. A machine that joined with the
   * command has no host key trusted yet (#3379): its fingerprint comes back to show, and `trust`
   * is that fingerprint once the person said it is the one the machine shows.
   */
  async link(host: string, provider: string, workspace: string, startWhenUsed: boolean, stopWhenIdleMinutes: number | undefined,
    trust?: string): Promise<LinkOutcome> {
    try {
      await this.caller.call("machines/link", {
        host: host as MachineRef, provider: provider as ProviderID, workspace, startWhenUsed,
        ...(stopWhenIdleMinutes === undefined ? {} : { stopWhenIdleMinutes }),
        ...(trust ? { trust } : {}),
      });
      return { linked: true };
    } catch (error) {
      const fingerprint = error instanceof CallFailed && error.code === Failure.hostKeyToTrust
        ? (error.data as { fingerprint?: string } | undefined)?.fingerprint : undefined;
      if (fingerprint) return { needsTrust: fingerprint };
      return { failed: describe(error) };
    }
  }

  /** The machines Add as Machine… installed, by name, linked to their workspace once they join. */
  private readonly linkOnJoin = new Map<string, { provider: string; workspace: string; trust?: string | undefined }>();

  /**
   * Add as Machine… (#3365), as the window's: the control plane installs Agents on `workspace` over
   * its own ssh, or a codespace from the machine that carries its provider (#3497), and the machine
   * is linked to it once it joins, so its
   * provider starts it again (#3348). `trust` is the host key's fingerprint, when the person said
   * it is the one the machine shows.
   */
  async install(destination: string, name: string, provider: string, workspace: string, trust?: string): Promise<InstallOutcome> {
    // Linked on join from the start (#3377): when the page stops waiting, the install goes on and
    // the machine still joins.
    // The key trusted for the install is the one the link keeps (#3379).
    const asked = name || destination;
    this.linkOnJoin.set(asked, { provider, workspace, trust });
    try {
      // The provider and workspace let the control plane install a carried codespace from its
      // carrying machine, with the token kept there (#3497).
      const answer = await this.caller.call("machines/install", {
        destination, name, provider: provider as ProviderID, workspace, ...(trust ? { trust } : {}),
      }) as
        { needsTrust?: string; name?: string } | null;
      this.linkOnJoin.delete(asked);
      if (answer?.needsTrust) return { needsTrust: answer.needsTrust };
      const joined = answer?.name || asked;
      this.linkOnJoin.set(joined, { provider, workspace, trust });
      return { added: joined };
    } catch (error) {
      if (!(error instanceof LinkDown)) this.linkOnJoin.delete(asked);
      return { failed: describe(error) };
    }
  }

  /**
   * Update… on a machine that needs it (#4122), as the window's: the control plane reaches
   * `destination` over its own ssh, checks it is `host`, copies its version of Agents there and
   * starts it again. `trust` is the host key's fingerprint, when the person said it is the one the
   * machine shows.
   */
  async update(host: string, destination: string, trust?: string): Promise<UpdateOutcome> {
    try {
      const answer = await this.caller.call("machines/update", {
        host: host as MachineRef, destination, ...(trust ? { trust } : {}),
      }) as { needsTrust?: string; name?: string } | null;
      if (answer?.needsTrust) return { needsTrust: answer.needsTrust };
      return { updated: answer?.name || destination };
    } catch (error) {
      return { failed: describe(error) };
    }
  }

  /** On each list of hosts: links the ones Add as Machine… installed that have joined since. */
  linkJoined(hosts: readonly ControlMachine[]): void {
    for (const [name, wanted] of this.linkOnJoin) {
      const host = hosts.find((h) => h.name === name && !h.workspace);
      if (!host) continue;
      this.linkOnJoin.delete(name);
      void this.caller.call("machines/link", {
        host: host.id as MachineRef, provider: wanted.provider as ProviderID, workspace: wanted.workspace,
        ...(wanted.trust ? { trust: wanted.trust } : {}),
      })
        .catch(() => undefined);
    }
  }

  /** Stop when idle, in minutes, of a linked machine; 0 is Never (#3729). */
  async setIdle(host: string, stopWhenIdleMinutes: number): Promise<string | null> {
    try {
      await this.caller.call("machines/setMachineOptions", { host: host as MachineRef, stopWhenIdleMinutes });
      return null;
    } catch (error) {
      return describe(error);
    }
  }

  async unlink(host: string): Promise<string | null> {
    try {
      await this.caller.call("machines/unlink", { host: host as MachineRef });
      return null;
    } catch (error) {
      return describe(error);
    }
  }

  /**
   * Stop. With agents at work there and no `confirmed`, answers the question to ask first;
   * otherwise null, or why the control plane refused it.
   */
  async stop(host: string, confirmed = false): Promise<StopAsk | string | null> {
    try {
      await this.caller.call("machines/stop", confirmed ? { host: host as MachineRef, confirmRunning: true } : { host: host as MachineRef });
      return null;
    } catch (error) {
      if (!confirmed && error instanceof CallFailed && error.code === Failure.agentsWorking) return { host, question: error.message };
      return describe(error);
    }
  }

  /** A provider's New Machine form (#4634), for New Machine and a pool's size and region. */
  options(provider?: string): Promise<ProviderOptions> {
    return this.caller.call("providers/options", provider ? { id: provider as ProviderID } : {});
  }

  /** The person's warm pools (#5354), as the window's loadPools. A control plane before pools answers no such method, and
   * they go; one that cannot be reached keeps the last list, with its time. */
  async loadPools(): Promise<void> {
    try {
      this.pools.value = (await this.caller.call("pool/list", {})).pools;
      this.poolsReadAt.value = Date.now();
      this.poolsHere.value = true;
    } catch (error) {
      if (error instanceof CallFailed && error.code === methodNotFound) this.poolsHere.value = false;
      return;
    }
    for (const provider of new Set(this.pools.value.map((p) => p.provider))) {
      if (this.poolPrices.value[provider]) continue;
      const options = await this.options(provider).catch(() => null);
      if (!options) continue;
      const prices: Record<string, number> = {};
      for (const field of formFields(options.schema)) {
        for (const [choice, cost] of Object.entries(field.costs ?? {})) {
          const price = hourly(cost);
          if (price !== null) prices[choice] = price;
        }
      }
      this.poolPrices.value = { ...this.poolPrices.value, [provider]: prices };
    }
  }

  /** Save on a warm pool's form: null once it is kept, or why not, in the control plane's words. */
  async setPool(set: WarmPoolSet): Promise<string | null> {
    try {
      await this.caller.call("pool/set", set);
      await this.loadPools();
      return null;
    } catch (error) {
      return describe(error);
    }
  }

  /** Delete… on a pool: it and its ready machines go; claimed machines stay. */
  async deletePool(id: string): Promise<string | null> {
    try {
      await this.caller.call("pool/delete", { id });
      await this.loadPools();
      return null;
    } catch (error) {
      return describe(error);
    }
  }

  /** Make with Start from a warm pool (#5354, spec "A claim"): the oldest ready machine of a pool of this provider and
   * size, bound with the person's Stop when idle; with none ready by now, a new machine, and the answer says so. */
  claim(claim: WarmPoolClaim): Promise<WarmPoolClaimed> {
    return this.caller.call("pool/claim", claim);
  }
}
