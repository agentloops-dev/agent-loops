import type { ComponentChild } from "preact";
import { signal } from "@preact/signals";
import { useEffect } from "preact/hooks";
import type { Tone } from "../src/model/messageKinds";
import type { Store } from "../src/model/store";
import { toWireDate } from "../src/protocol/dates";
import type { Agent, ControlMachine, MachineRef, Project, TranscriptEntryKind, URLString, UUID } from "../src/protocol/generated";
import { Ask } from "../src/views/Ask";
import { EntryRow } from "../src/views/chat/Rows";
import { Icon } from "../src/views/Icon";
import { LastUpdate } from "../src/views/LastUpdate";
import { ListPage } from "../src/views/ListPage";
import { MachinePicker } from "../src/views/MachinePicker";
import { ProjectChoices } from "../src/views/NewMachineSheet";
import { Alerts, ask, FieldNote, MessageBanner, Toast } from "../src/views/MessageKinds";
import { SessionRow } from "../src/views/SessionRow";

const nothing = () => {};
const time = Date.now();
const id = "00000000-0000-4000-8000-000000000001" as UUID;
const at = toWireDate(new Date(time));
const agent: Agent = {
  id, title: "Review the draft", runtimeID: "codex", cwd: "file:///Projects/Example" as URLString,
  state: "finished", createdAt: at, lastActivityAt: at,
  availableCommands: [], advertisedOptions: [], startOptions: { values: {}, extraArguments: [] },
};
const machine: ControlMachine = {
  id: "local:example" as MachineRef, name: "Build machine", platform: "linux", version: "1", state: "online", reach: "local",
};
const pickerStore = {
  hosts: signal([machine]),
  planeHas: () => true,
  link: { call: async () => ({ machines: [machine], total: 1 }) },
} satisfies Record<string, unknown>;

const tones: Record<string, Tone> = { info: "neutral", busy: "neutral", warning: "warning", failure: "failure", success: "success" };
const words: Record<string, string> = {
  info: "The draft is ready to review.", success: "Changes saved.", warning: "Storage is nearly full.",
  failure: "Could not save changes.", busy: "Saving changes…",
};
const sheetPrimary: Record<string, string> = { busy: "Creating…", failed: "Try Again", warning: "Replace Draft" };
const ages: Record<string, number> = { "just now": 0, minutes: 5, hours: 2 * 60, days: 3 * 24 * 60 };
const entries: Record<string, TranscriptEntryKind> = {
  normal: { agentMessage: { text: "The draft is ready to review." } },
  working: { toolCall: { _0: { title: "Run swift test", status: "in_progress", content: [], locations: [] } } },
  failure: { toolCall: { _0: { title: "Run swift test", status: "failed", content: [], locations: [] } } },
};

function galleryProject(id: string, name: string, repo: string): Project {
  return {
    id, name, owner: "example", folders: [], mayChange: true,
    repository: { url: `https://github.com/example/${repo}.git`, branch: "main" },
  };
}

const machineProjects = [
  galleryProject("p1", "payments-api", "payments-api"),
  galleryProject("p2", "shop-web", "shop-web"),
  galleryProject("p3", "data-pipeline", "data-pipeline"),
];

function MachineProjectChoicesSample({ state }: { state: string }) {
  const filtered = state === "filtered";
  return (
    <div class="connect-sheet">
      <div class="token-form">
        <fieldset class="pool-projects">
          <legend>Projects to pull</legend>
          <ProjectChoices projects={machineProjects} picked={new Set(["p1"])} setPicked={nothing}
            term={filtered ? "shop" : ""} setTerm={nothing} page={0} setPage={nothing} />
          <p class="small quiet">The machine pulls each one from its Git address, then runs its .agents/setup.sh.</p>
        </fieldset>
      </div>
    </div>
  );
}

function AlertSample() {
  useEffect(() => { void ask("Delete the draft?\n\nThis removes the draft from the project."); }, []);
  return <Alerts />;
}

export const samples: Record<string, (state: string) => ComponentChild> = {
  Button: (state) => <button disabled={state === "disabled"}>Save draft</button>,
  "Primary button": (state) => <button class="prominent" disabled={state === "disabled"}>Save draft</button>,
  "Card button": (state) => <button class="gallery-wrap" disabled={state === "disabled"}>Save a copy of the draft</button>,
  "Icon button": (state) => (
    <span class="gallery-icons">
      <button type="button" class="icon" aria-label="Close" title="Close" disabled={state === "disabled"}><Icon name="x" /></button>
      <button type="button" class="icon" aria-label="Reload" title="Reload" disabled={state === "disabled"}><Icon name="refresh-cw" /></button>
    </span>
  ),
  Link: (state) => <button type="button" class="link" disabled={state === "disabled"}>Show Logs</button>,
  Row: (state) => <SessionRow agent={agent} onPick={nothing} chosen={state.startsWith("selected")} inSidebar />,
  "Request card": (state) => (
    <Ask glyph="hand" title="Continue with the draft?" label="Draft approval" asker="Review the draft · Codex"
      inert={state !== "waiting"} decline={<button class="link" disabled={state !== "waiting"}>Decline</button>}
      buttons={<button class="prominent" disabled={state !== "waiting"}>Continue</button>}>
      <div class="question"><p>Review the draft before it is shared.</p></div>
      {state === "answered" && <p class="answered" role="status">Answered on another device.</p>}
      {state === "inert" && <p class="answered" role="status">The session stopped before this was answered.</p>}
    </Ask>
  ),
  "List page": (state) => (
    <ListPage title="Connectors" findPrompt="Find connectors" addTitle="Add Connector…" emptyMessage="No connectors in Example."
      noMatchesMessage="No connectors match in Example." open={nothing} add={nothing} startFind={state === "no matches" ? "zzz" : ""}
      rows={state === "rows" ? [
        { id: "a", name: "github", kind: "http", state: "Works" },
        { id: "b", name: "build", kind: "stdio · run in each session", state: "Sign in again" },
      ] : []} />
  ),
  Section: () => <section aria-labelledby="gallery-section"><h3 class="section-head" id="gallery-section">Connection</h3><p>Connected to the build machine.</p></section>,
  Sheet: (state) => (
    <dialog class="sheet" open>
      <h2>New draft</h2>
      <div class="sheet-body">
        <label class="field">Name <input type="text" value="Release notes" disabled={state === "busy"} /></label>
        {state === "failed" && <p class="sheet-note failure" role="alert">Could not create the draft: the machine is offline.</p>}
        {state === "warning" && <p class="sheet-note attention" role="status">A draft named Release notes is there already.</p>}
      </div>
      <div class="sheet-actions">
        <button disabled={state === "busy"}>Cancel</button>
        <button class="prominent" disabled={state === "busy"}>{sheetPrimary[state] ?? "Create"}</button>
      </div>
    </dialog>
  ),
  Banner: (state) => <MessageBanner tone={tones[state]!} busy={state === "busy"}>{words[state]}</MessageBanner>,
  "Field note": (state) => <FieldNote tone={state === "info" ? "neutral" : state === "warning" ? "attention" : "failure"}>{words[state]}</FieldNote>,
  "Sheet note": (state) => <p class={`sheet-note ${state === "warning" ? "attention" : state}`}>{words[state]}</p>,
  Toast: (state) => <Toast toast={{ tone: tones[state]!, words: words[state]!, close: nothing }} />,
  Alert: () => <AlertSample />,
  "Empty state": () => <section class="chat empty"><p>No drafts yet.</p></section>,
  Loading: (state) => <span role="status"><span class="spinner" aria-hidden="true" /> {state === "refresh" ? "Refreshing…" : "Loading…"}</span>,
  Switch: (state) => <label class="switch-row"><input type="checkbox" role="switch" defaultChecked={state === "on"} disabled={state === "disabled"} /> On hold</label>,
  Picker: (state) => <MachinePicker store={pickerStore as unknown as Store} value={machine.id} label="Machine" onPick={nothing} disabled={state === "disabled"} />,
  Field: (state) => (
    <div class="card"><label class="field">Name
      <input value={state === "failure" ? "" : "Release notes"} disabled={state === "disabled"}
        aria-invalid={state === "failure"} aria-describedby={state === "failure" ? "gallery-name-error" : undefined} />
      {state === "failure" && <FieldNote id="gallery-name-error">Enter a name.</FieldNote>}
    </label></div>
  ),
  Chip: (state) => <span class={state === "attention" ? "chip attention" : "chip"}>{state === "attention" ? "Update" : "Draft"}</span>,
  "Last update": (state) => <LastUpdate at={time - ages[state]! * 60_000} />,
  "Machine project choices": (state) => <MachineProjectChoicesSample state={state} />,
  "Notice or transcript row": (state) => <EntryRow entry={{ id, at, kind: entries[state]! }} />,
};
