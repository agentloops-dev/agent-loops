import { useEffect } from "preact/hooks";
import type { Store } from "../model/store";
import { accountLines, newestAt, recentOperation, secretLines, shortAgo, statusSecretsWords, type StatusLine } from "../model/statusSecrets";

type List = "secrets" | "accounts";

/** A Status list's lines, from what the store last read. */
function statusLines(store: Store, list: List): StatusLine[] {
  const status = store.userScopeStatus.value;
  if (!status) return [];
  return list === "secrets" ? secretLines(status.secrets) : accountLines(status.accounts, status.secrets);
}

/** Reads the lists when the Status section opens and on each control/userSettingsChanged. */
export function useUserScopeStatus(store: Store, on: boolean) {
  const changes = store.userScopeChanges.value;
  useEffect(() => { if (on) void store.loadUserScopeStatus(); }, [changes, on]);
}

/** The operation and its age move to the page row's help. */
export function statusHelp(store: Store, list: List): string | undefined {
  const lines = statusLines(store, list);
  const at = newestAt(lines);
  if (at === null) return undefined;
  const title = (id: string) => Object.values(store.agents.value).flat().find((a) => a.id === id)?.title;
  return [statusSecretsWords.lastLabel, recentOperation(lines, Date.now(), title), shortAgo(at)].filter(Boolean).join(" ");
}
