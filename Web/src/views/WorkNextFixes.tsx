// The Fix column of Work ▸ Next (#8278, epic #8210; wireframes v2): next to each reason a row waits for, the action that
// fixes it. The first is prominent. Show places opens a popover with the sessions that use the places; Raise estimate…
// opens a sheet with the spend against the estimate; Limits… and Turn Autopilot on… open Project Settings at that pane.
// Work ▸ Autopilot activity draws one fix on a line with the same buttons. The Mac draws the same
// (Shared/UI/Work/WorkNextFixes.swift).
import { useSignal } from "@preact/signals";
import { useEffect, useRef } from "preact/hooks";
import type { AutopilotRoom, AutopilotStatus, ForgeProgress, URLString, AutopilotBudget } from "../protocol/generated";
import type { Store } from "../model/store";
import { sessionHost } from "../model/lineage";
import { folderKey } from "../model/groups";
import {
  epicNode, fixHelp, fixTitle, noPlaces, placesHead, placesTitle, raiseLine, raiseNow, raiseResumes, raiseSpent, raiseSuggested,
  raiseTitle, raiseVerdict, raiseWords, autopilotRowOf, type ActivityLog, type Fix,
} from "../model/workNext";
import type { ProjectPane } from "../model/projectSettings";
import { go, routeHash } from "../route";
import { policyItem } from "../model/policyLayers";
import { Modal } from "./Modal";
import { ProjectSettingsModal } from "./ProjectSettings";

/** Autopilot's answer for a project's folder, as Next and Autopilot activity hold it. */
export type Held = { status: AutopilotStatus; host: string; folder: string } & ActivityLog;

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
    <div class="popover next-places" role="dialog" aria-label={placesTitle} ref={at}>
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

/** What Raise estimate… opens for. */
export type RaiseAsk = { ref: string; title: string; progress?: ForgeProgress | undefined; budget: AutopilotBudget };

/** Raise estimate… (#8278 with #8277): spend against the estimate, a new estimate in dollars and hours, and whether
 * that value resumes the epic. */
export function RaiseEstimateModal({ ask, close, raise }: { ask: RaiseAsk; close: () => void; raise: (dollars: number, hours: number) => void }) {
  const suggested = raiseSuggested(ask.budget);
  const dollars = useSignal(String(suggested.dollars));
  const hours = useSignal(String(suggested.hours));
  const d = Number(dollars.value), h = Number(hours.value);
  const ok = d > 0 && h >= 0 && dollars.value.trim() !== "" && hours.value.trim() !== "";
  const resumes = ok && raiseResumes(ask.budget, d);
  const b = ask.budget;
  return (
    <Modal label={raiseTitle(ask.ref, ask.title)} close={close}>
      <form class="sheet-body next-raise" onSubmit={(e) => { e.preventDefault(); if (ok) { raise(d, h); close(); } }}>
        <h2>{raiseTitle(ask.ref, ask.title)}</h2>
        <p class="sheet-note">{raiseLine(b)}</p>
        <p>{raiseSpent(b, ask.progress)}<br />{raiseNow(b)}</p>
        <label class="field">
          <span>{raiseWords.dollarsLabel}</span>
          <input type="number" min="0" step="any" inputMode="decimal" value={dollars.value} autoFocus
            onInput={(e) => { dollars.value = e.currentTarget.value; }} />
        </label>
        <label class="field">
          <span>{raiseWords.hoursLabel}</span>
          <input type="number" min="0" step="any" inputMode="decimal" value={hours.value}
            onInput={(e) => { hours.value = e.currentTarget.value; }} />
        </label>
        <p class={`sheet-note${resumes ? "" : " attention"}`} role="status">{raiseVerdict(b, Number.isFinite(d) ? d : 0)}</p>
        <div class="sheet-actions">
          <button type="button" onClick={close}>{raiseWords.cancel}</button>
          <button type="submit" class="prominent" disabled={!ok}>{resumes ? raiseWords.raiseAndResume : raiseWords.raise}</button>
        </div>
      </form>
    </Modal>
  );
}

/** Raise and resume (#8278): the epic's new estimate (#8277), then, when it resumes the epic, autopilot/resume, so its
 * row does not wait for the next run. The status after the resume, or null when it did not resume. */
export async function raiseEstimate(store: Store, held: Held, ask: RaiseAsk, dollars: number, hours: number): Promise<AutopilotStatus | null> {
  const node = epicNode(ask.ref);
  if (!node) return null;
  await store.link.call("lineage/setEpicEstimate", { node, dollars, hours }, held.host);
  const row = autopilotRowOf(held.status, ask.ref);
  if (!raiseResumes(ask.budget, dollars) || !row) return null;
  return store.link.call("autopilot/resume", { folder: held.folder as URLString, ref: row.ref }, held.host);
}

/** A fix that only opens a place: a session, a page of Work, a run on the forge, Project Settings or a machine's page.
 * Project Settings is asked of the page through settings. The ones that write are the page's. */
export function openFix(store: Store, f: Fix, held: Held | null, settings: (pane: ProjectPane) => void) {
  switch (f.kind) {
    case "goTo": go({ nav: "work", section: "issue", item: f.ref }); return;
    case "showPullRequests": go({ nav: "work", section: "pr" }); return;
    // The session limit is the policy's (#8907): the folder's layer in Agents ▸ Policy.
    case "limits": if (held) go({ nav: "settings", section: "settings", item: policyItem(held.folder) }); return;
    case "turnOn": settings("autopilot"); return;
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

/** Project Settings of the folder Autopilot's status came from, at a pane: Limits… and Turn Autopilot on…. */
export function SettingsAt({ store, held, pane, close }: { store: Store; held: Held; pane: ProjectPane; close: () => void }) {
  const path = (f: string) => folderKey(f.replace(/^file:\/\//, ""));
  const summary = (store.folders.value[held.host] ?? []).find((s) => path(s.folder.folder) === path(held.folder));
  if (!summary) return null;
  return (
    <ProjectSettingsModal store={store} host={held.host} folder={summary.folder.folder} summary={summary} down={false} close={close}
      startPane={pane} openFolder={close} />
  );
}
