import { useEffect, useState } from "preact/hooks";
import type { Store } from "../model/store";
import type { ControlMachine, MachineSetupStep, SetupRootCommand, SetupRootLog, SetupScript } from "../protocol/generated";
import { Capability } from "../protocol/capabilities.generated";
import { describe } from "../model/errors";
import { rootCommandAfter, rootCommandLead, rootSudoWarning } from "../model/machineSetup";
import { flagOn } from "../model/featureFlags";
import { signRecord } from "../wire/lockRecords";
import { EditDiff } from "./chat/Rows";
import { Icon } from "./Icon";
import { LastUpdate } from "./LastUpdate";
import { Modal } from "./Modal";

export function showsSetupScripts(store: Store, host: string, capability: Parameters<Store["has"]>[1] = Capability.hostMachineSetup2): boolean {
  return flagOn("machine-scripts") && store.has(host, capability);
}

export async function approveSetupScript(store: Store, sender: string, script: SetupScript, target?: string) {
  const source = await store.machineLock.signer();
  if (!source) throw new Error("Join your machine lock to approve a script.");
  if (!script.hash || !script.size) throw new Error(script.problem ?? "This script cannot be read.");
  const content = new TextEncoder().encode(JSON.stringify({ hash: script.hash, size: script.size }));
  const approval = await signRecord(source.signer, source.state, {
    kind: "setup.script", subject: script.name, scope: target ? `m:${target}` : "made", seq: script.nextSeq,
  }, content);
  if (target) await store.link.call("setup/send", { host: target, approval }, sender);
  else await store.link.call("setup/approve", { script: script.name, approval }, sender);
}

export function needsMadeApproval(script: SetupScript): boolean {
  return script.present && (script.changed || !script.approvals.some((approval) => approval.scope === "made"));
}

export function ScriptDiff({ script }: { script: SetupScript }) {
  return <EditDiff diff={{ type: "diff", path: `${script.name}.sh`, newText: script.text ?? "",
    ...(script.approvedText === undefined ? {} : { oldText: script.approvedText }) }} />;
}

export function MachineScriptActions({ store, row, step }: { store: Store; row: ControlMachine; step?: MachineSetupStep }) {
  const sender = store.macHostID.value;
  const senderCanRead = !!sender && store.has(sender, Capability.hostMachineSetup1);
  const [read, setRead] = useState<{ script?: SetupScript; at: number } | null>(null);
  const [problem, setProblem] = useState<string>();
  const [review, setReview] = useState<SetupScript>();
  const [working, setWorking] = useState(false);
  useEffect(() => {
    if (!sender || !senderCanRead) return;
    let live = true;
    void store.link.call("setup/scripts", {}, sender).then(({ scripts }) => {
      const script = scripts.find((item) => item.name === "setup");
      if (live) setRead({ ...(script && { script }), at: Date.now() });
    }).catch((error: unknown) => { if (live) setProblem(describe(error)); });
    return () => { live = false; };
  }, [store, sender, senderCanRead, step?.state, step?.hash]);
  const script = read?.script;
  const canReview = !!sender && script?.text !== undefined && !!script.text && (!step ||
    ((step.state === "done" || step.state === "failed") && step.hash !== script.hash));
  const canRun = !!step?.hash && (step.state === "done" || step.state === "failed");
  const apply = async (action: () => Promise<unknown>) => {
    setWorking(true);
    setProblem(undefined);
    try {
      await action();
      setReview(undefined);
    } catch (error) {
      setProblem(describe(error));
    } finally {
      setWorking(false);
    }
  };
  return (
    <div class="setup-actions">
      <div class="row-actions">
        {canReview && <button type="button" disabled={working} onClick={() => setReview(script)}>Send Set-up…</button>}
        {canRun && <button type="button" disabled={working}
          onClick={() => void apply(() => store.link.call("setup/run", {}, row.id))}>Run Again</button>}
        {read && <LastUpdate at={read.at} />}
      </div>
      {problem && !review && <p class="small failure" role="alert">{problem}</p>}
      {review && sender && (
        <Modal label={`Review setup.sh for ${row.name}`} close={() => setReview(undefined)} keep={() => working}>
          <div class="sheet-body">
            <h2>Review setup.sh for {row.name}</h2>
            <p>It runs as your user. This approval applies to {row.name}.</p>
            <ScriptDiff script={review} />
            {!store.machineLock.canSign() && <p class="small quiet">Join your machine lock to approve this script.</p>}
            {problem && <p class="failure" role="alert">{problem}</p>}
            <div class="sheet-actions">
              <button type="button" disabled={working} onClick={() => setReview(undefined)}>Cancel</button>
              <button type="button" class="prominent" disabled={working || !store.machineLock.canSign()}
                onClick={() => void apply(() => approveSetupScript(store, sender, review, row.id))}>Approve and Send</button>
            </div>
          </div>
        </Modal>
      )}
    </div>
  );
}

export function RootSetupActions({ store, row, failed = false }: { store: Store; row: ControlMachine; failed?: boolean }) {
  const sender = store.macHostID.value;
  const [mode, setMode] = useState<"command" | "log">();
  const [command, setCommand] = useState<SetupRootCommand>();
  const [log, setLog] = useState<SetupRootLog>();
  const [problem, setProblem] = useState<string>();
  const [copied, setCopied] = useState(false);
  const [checking, setChecking] = useState(false);
  useEffect(() => {
    if (!mode) return;
    let live = true;
    setCommand(undefined);
    setLog(undefined);
    setProblem(undefined);
    setCopied(false);
    const failedRead = (error: unknown) => { if (live) setProblem(describe(error)); };
    if (mode === "command" && sender) {
      void store.link.call("setup/rootCommand", {}, sender).then((value) => { if (live) setCommand(value); }, failedRead);
    } else if (mode === "log") {
      void store.link.call("setup/rootLog", {}, row.id).then((value) => { if (live) setLog(value); }, failedRead);
    }
    return () => { live = false; };
  }, [mode, row.id, sender, store]);
  const check = async () => {
    setChecking(true);
    try {
      if (failed) await store.link.call("machines/retrySetup", { host: row.id });
      else await store.link.call("setup/rootAgain", { rest: false }, row.id);
      setMode(undefined);
    } catch (error) {
      setProblem(describe(error));
    } finally {
      setChecking(false);
    }
  };
  if (!showsSetupScripts(store, row.id, Capability.machineRootSetup1)) return null;
  const title = mode === "log" ? `root.log on ${row.name}` : `Set up ${row.name} as root`;
  return (
    <div class="row-actions setup-actions">
      {sender && showsSetupScripts(store, sender, Capability.machineRootSetup1) && (
        <button type="button" onClick={() => setMode("command")}>{failed ? "Copy Root Command…" : "Set Up as Root…"}</button>
      )}
      {failed && <button type="button" onClick={() => setMode("log")}>Show Log</button>}
      {mode && (
        <Modal label={title} close={() => setMode(undefined)} keep={() => checking}>
          <div class="sheet-body">
            <h2>{title}</h2>
            {mode === "command" && <p>{rootCommandLead(row.name, failed)}</p>}
            {command && <>
              <pre class="setup-output">{command.command}</pre>
              <p class="small quiet">{rootCommandAfter}</p>
            </>}
            {mode === "command" && <p class="small setup-warning"><Icon name="triangle-alert" />{rootSudoWarning(row.name)}</p>}
            {log && <>
              {log.cut && <p class="small quiet">Last 64 KB</p>}
              <pre class="setup-output">{log.text || "root.sh has no log on this machine."}</pre>
            </>}
            {problem && <p class="failure" role="alert">{problem}</p>}
            {!command && !log && !problem && <p class="small quiet">Reading…</p>}
            <div class="sheet-actions">
              {command && <>
                <button type="button" onClick={() => void navigator.clipboard.writeText(command.command)
                  .then(() => setCopied(true), (error: unknown) => setProblem(describe(error)))}>{copied ? "Copied" : "Copy Command"}</button>
                <button type="button" disabled={checking} onClick={() => void check()}>Check</button>
              </>}
              <button type="button" disabled={checking} onClick={() => setMode(undefined)}>Done</button>
            </div>
          </div>
        </Modal>
      )}
    </div>
  );
}

/** The script a set-up step runs, by its name: root.sh for Root set-up, setup.sh for Your set-up (#7929). */
export function stepScript(step: MachineSetupStep): "root" | "setup" | undefined {
  return step.id === "root" ? "root" : step.id === "user" ? "setup" : undefined;
}

/** root.sh or setup.sh as a link on its step (#7929), as the Mac window's: it opens the script on the Mac that keeps
 * it, in TextEdit, so it does not run. The web page has no editor for it, and cannot write a new one. */
export function ScriptLink({ store, step }: { store: Store; step: MachineSetupStep }) {
  const sender = store.macHostID.value;
  const name = stepScript(step);
  const [note, setNote] = useState<{ text: string; failed: boolean }>();
  if (!name || !sender || !showsSetupScripts(store, sender, Capability.hostMachineSetup1) || !store.has(sender, Capability.mac1)) {
    return null;
  }
  const file = `${name}.sh`;
  const open = async () => {
    setNote(undefined);
    try {
      const { folder, scripts } = await store.link.call("setup/scripts", {}, sender);
      if (!folder) throw new Error("Your Mac has no home folder for scripts.");
      if (!scripts.find((script) => script.name === name)?.present) {
        throw new Error(`${file} is not on your Mac yet. Make it with New ${file} in Settings ▸ Machines ▸ Machine scripts on your Mac.`);
      }
      await store.link.call("mac/open", { path: `${folder}/${file}`, app: "TextEdit" }, sender);
      setNote({ text: `${file} is open in TextEdit on your Mac.`, failed: false });
    } catch (error) {
      setNote({ text: describe(error), failed: true });
    }
  };
  return (
    <span class="setup-script">
      <button type="button" class="link" title={`Open ${file} to edit it on your Mac. It does not run.`}
        aria-label={`Edit ${file}`} onClick={() => void open()}>{file}</button>
      {note && <span class={note.failed ? "small failure" : "small quiet"} role={note.failed ? "alert" : "status"}> {note.text}</span>}
    </span>
  );
}
