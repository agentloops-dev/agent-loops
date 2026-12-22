// The Fix column of Work ▸ Autopilot (#8278, epic #8210; wireframes v2): next to each reason a row waits for, the action that
// fixes it. The first is prominent. Show places opens a popover with the sessions that use the places; Limits… and Turn
// Autopilot on… open Project Settings at that pane.
// The Mac draws the same
// (Shared/UI/Work/WorkNextFixes.swift).
import { useSignal } from "@preact/signals";
import { useEffect, useRef } from "preact/hooks";
import type { AutopilotRoom, AutopilotStatus } from "../protocol/generated";
import type { Store } from "../model/store";
import { sessionHost } from "../model/lineage";
import { fixHelp, fixTitle, noPlaces, placesHead, placesTitle, type Fix } from "../model/workNext";
import { go, route, routeHash } from "../route";
import { policyItem } from "../model/policyLayers";

/** Autopilot's answer for a project's folder. */
export type Held = { status: AutopilotStatus; host: string; folder: string };

/** A session's chat, when the page knows it. */
export function chatOf(store: Store, id: string | undefined) {
  const host = id ? sessionHost(store.agents.value, id) : undefined;
  const session = host && id ? store.agent(host, id) : undefined;
  return host && session ? { host, folder: session.worktree?.folder || session.cwd, session: session.id } : undefined;
}

/** The fixes of a row or a line. Show places opens its popover here; every other fix is the page's to do. */
export function FixButtons({ store, fixes, room, act, prominent = true }: {
  store: Store; fixes: readonly Fix[]; room?: AutopilotRoom | undefined; act: (f: Fix) => void; prominent?: boolean;
}) {
  const places = useSignal(false);
  if (fixes.length === 0) return null;
  return (
    <span class="next-fixes">
      {fixes.map((f, i) => (
        <span key={f.kind + i} class="next-fix">
          <button type="button" class={i === 0 && prominent ? "prominent small" : "small"} title={fixHelp(f)}
            aria-expanded={f.kind === "showPlaces" ? places.value : undefined}
            onClick={() => { if (f.kind === "showPlaces") places.value = !places.value; else act(f); }}>{fixTitle(f)}</button>
          {f.kind === "showPlaces" && places.value && <PlacesPopover store={store} room={room} close={() => { places.value = false; }} />}
        </span>
      ))}
    </span>
  );
}

/** Show places: the running sessions that use the folder's places, oldest first. Each opens its chat. */
function PlacesPopover({ store, room, close }: { store: Store; room: AutopilotRoom | undefined; close: () => void }) {
  const at = useRef<HTMLDivElement>(null);
  // Escape, or a click outside it and its button, closes it.
  useEffect(() => {
    const onEscape = (e: KeyboardEvent) => { if (e.key === "Escape") { e.stopPropagation(); close(); } };
    const away = (e: Event) => {
      const t = e.target as Element | null;
      if (!at.current?.contains(t) && !at.current?.parentElement?.contains(t)) close();
    };
    addEventListener("keydown", onEscape);
    addEventListener("pointerdown", away);
    return () => { removeEventListener("keydown", onEscape); removeEventListener("pointerdown", away); };
  }, []);
  return (
    <div class="popover next-places" role="dialog" aria-label="Project session places" ref={at}>
      <p class="next-places-head"><strong>{room ? placesHead(room) : placesTitle}</strong></p>
      {room && room.places.length > 0 ? (
        <ul>
          {room.places.map((id) => {
            const chat = chatOf(store, id);
            const title = chat ? store.agent(chat.host, id)?.title : undefined;
            return (
              <li key={id}>
                {chat ? <a class="link" href={routeHash(chat)} onClick={close}>{title || "Session"}</a> : <span class="quiet">Session</span>}
              </li>
            );
          })}
        </ul>
      ) : <p class="quiet small">{noPlaces}</p>}
    </div>
  );
}

/** A fix that only opens a place: a session, a page of Work, a run on the forge, Project Settings or a machine's page.
 * The fixes that write are the page's. */
export function openFix(store: Store, f: Fix, held: Held | null) {
  switch (f.kind) {
    case "goTo": go({ nav: "work", section: "issue", item: f.ref }); return;
    // The session limit is the policy's (#8907): the folder's layer in Agents ▸ Policy.
    case "limits": if (held) go({ nav: "settings", section: "settings", item: policyItem(held.folder) }); return;
    case "turnOn": go({ nav: "work", section: "next", query: route.peek().query }); return;
    case "machineUse": if (held) go({ nav: "machines", section: `machine-${held.host}` }); return;
    case "openFixMain": case "lastLead": case "openLead": {
      const chat = chatOf(store, f.session);
      if (chat) go(chat);
      return;
    }
    case "openRun": window.open(f.url, "_blank", "noopener"); return;
    default: return;
  }
}
