// What a new session may reach beyond its own folder (PromptBar's reach chip and AgentReachView):
// other folders on the same host, sent as the start's additionalDirectories. A browser can't pick
// a folder on the host, so one is typed as its path. Connectors are chosen in the window.
import { useSignal } from "@preact/signals";
import { useEffect } from "preact/hooks";
import { folderRefusal } from "../model/startForm";

/** Under Reach in the Worktree list: how many folders, as the window says it, else what it is for. */
export function reachTitle(folders: readonly string[]): string {
  return folders.length ? `Reach: ${folders.length + 1} folders` : "Reach: folders and connectors…";
}

/** A typed absolute path as the file URL the host takes, or null when it isn't one. */
export function folderURL(path: string): string | null {
  const trimmed = path.trim().replace(/\/+$/, "");
  if (!trimmed.startsWith("/")) return null;
  return "file://" + encodeURI(trimmed) + "/";
}

/** Reach's popover (#10093): opened from the Worktree pill's list, closed by a click outside `anchor` or Escape. */
export function ReachPopover({ folders, change, close, anchor }: {
  folders: string[]; change: (folders: string[]) => void; close: () => void;
  anchor: { readonly current: HTMLElement | null };
}) {
  const typed = useSignal("");
  const said = useSignal<string | null>(null);
  useEffect(() => {
    const outside = (e: Event) => { if (!anchor.current?.contains(e.target as Node)) close(); };
    const onEscape = (e: KeyboardEvent) => { if (e.key === "Escape") close(); };
    addEventListener("pointerdown", outside);
    addEventListener("keydown", onEscape);
    return () => { removeEventListener("pointerdown", outside); removeEventListener("keydown", onEscape); };
  }, []);
  const add = () => {
    const url = folderURL(typed.value);
    if (!url) {
      said.value = "Type the folder's full path, starting with /.";
      return;
    }
    if (!folders.includes(url)) {
      const refused = folderRefusal(folders, url);
      if (refused) { said.value = refused; return; }
      change([...folders, url]);
    }
    typed.value = "";
    said.value = null;
  };

  return (
    <div class="popover up reach-popover" role="dialog" aria-label="Reach">
      <p class="small quiet">Besides its own folder, the agent may read and write in:</p>
      {folders.length > 0 && (
        <ul class="reach-folders">
          {folders.map((url) => {
            const path = decodeURI(url.replace(/^file:\/\//, "")).replace(/\/$/, "");
            return (
              <li key={url}>
                <span title={path}>{path}</span>
                <button class="remove" aria-label={`Remove ${path}`} onClick={() => change(folders.filter((f) => f !== url))}>×</button>
              </li>
            );
          })}
        </ul>
      )}
      <div class="reach-add">
        <input aria-label="Folder path" placeholder="/path/to/folder" value={typed.value} autoFocus
          onInput={(e) => { typed.value = (e.currentTarget as HTMLInputElement).value; said.value = null; }}
          onKeyDown={(e) => { if (e.key === "Enter") { e.preventDefault(); add(); } }} />
        <button onClick={add} disabled={!typed.value.trim()}>Add</button>
      </div>
      {said.value && <p class="failure small" role="status">{said.value}</p>}
      <p class="faint small">Connectors are chosen in the window.</p>
    </div>
  );
}
