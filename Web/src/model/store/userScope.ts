// Part of the Store (#5384): userScope.
import type { OutsideAccounts } from "../../protocol/generated";
import { describe } from "../errors";
import type { Store } from "../store";

export const userScopeMethods = {
  /** The files, or why they could not be read (#3368). */
  async agentConfigEditorFiles(this: Store, host: string, folder: string | undefined, kind: "skills" | "workflows") {
    return this.link.call("agentConfig/editorFiles", { folder: folder as never, kind }, host)
      .catch((error: unknown) => ({ problem: describe(error) }));
  },
  async saveAgentConfigEditorFile(this: Store, host: string, folder: string | undefined,
    kind: "skills" | "workflows", path: string, content: string, remove: boolean): Promise<string | null> {
    try {
      await this.link.call("agentConfig/editorSave", { folder: folder as never, kind, path, content, delete: remove }, host);
      if (kind === "workflows" && folder !== undefined) await this.loadWorkflows(host, folder);
      return null;
    } catch (error) { return describe(error); }
  },
  /** Reads Status ▸ Secrets and Status ▸ Accounts' lists into userScopeStatus (#4161). */
  async loadUserScopeStatus(this: Store) {
    try {
      const [names, settings] = await Promise.all([this.link.call("user/secretNames", {}), this.link.call("user/settings", {})]);
      this.userScopeStatus.value = { secrets: names.secrets, accounts: (settings.accounts as OutsideAccounts | undefined)?.accounts ?? [] };
    } catch {
      // A control plane with no user scope: the pages say there is nothing yet.
    }
  },
};
