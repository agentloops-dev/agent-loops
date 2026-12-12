// Sign In… on a server's Claude, Codex or Grok (#3349, #7716): the machine has no browser, so the
// runtime's own sign-in runs there and gives a link to open here. Claude's page then gives a code
// to paste back; Codex and Grok give a code to type on the page. An API key is the other way in
// for Claude and Codex. An xAI key is XAI_API_KEY in Secrets.
// Not modal (#5203): a panel in the corner, drawn at the page's root from the store, so it stays
// while the person goes to other pages and the page under it works.
import { useEffect, useRef, useState } from "preact/hooks";
import type { RuntimeSignInStep } from "../protocol/generated";
import type { RuntimeSignInTarget, Store } from "../model/store";
import { describe } from "../model/errors";
import { machineSignInWords as words } from "../model/runtimes";
import { Icon } from "./Icon";
import { Modal } from "./Modal";

/** How many letters of the link's end always show: its middle is cut when it is long. */
const linkTail = 12;

/** Opens the sign-in panel for a runtime on a machine (#5203). */
export function signInRuntime(store: Store, target: RuntimeSignInTarget): void {
  store.runtimeSignIn.value = target;
}

/** The one sign-in panel, at the page's root; `closed` runs when it goes (the first build reads the runtimes again). */
export function RuntimeSignInPanel({ store, closed }: { store: Store; closed?: (host: string) => void }) {
  const target = store.runtimeSignIn.value;
  if (!target) return null;
  return (
    <RuntimeSignInDialog key={`${target.host}|${target.runtimeID}`} store={store} host={target.host}
      runtimeID={target.runtimeID} runtimeName={target.runtimeName} machine={target.machine}
      close={() => { store.runtimeSignIn.value = null; closed?.(target.host); }} />
  );
}

function RuntimeSignInDialog({ store, host, runtimeID, runtimeName, machine, close }: {
  store: Store; host: string; runtimeID: string; runtimeName: string; machine: string; close: () => void;
}) {
  const [step, setStep] = useState<RuntimeSignInStep>();
  const [byKey, setByKey] = useState(false);
  const [key, setKey] = useState("");
  const [busy, setBusy] = useState(false);
  const [starting, setStarting] = useState(false);
  const startingNow = useRef(false);
  const currentStep = useRef<RuntimeSignInStep>(undefined);
  const attempt = useRef(0);
  const receiving = useRef<string>(undefined);
  const left = useRef(false);
  const [problem, setProblem] = useState<string>();
  const [copied, setCopied] = useState<"link" | "code">();
  const [copies, setCopies] = useState(0);
  const [pasteRefused, setPasteRefused] = useState(false);

  const cancel = (previous: RuntimeSignInStep) =>
    store.signInFinish(host, previous.signInID, { cancel: true }).catch(() => {});
  const start = async () => {
    if (startingNow.current || left.current) return;
    startingNow.current = true;
    setStarting(true);
    attempt.current += 1;
    const previous = currentStep.current;
    currentStep.current = undefined;
    setStep(undefined);
    setBusy(false);
    setCopied(undefined);
    setPasteRefused(false);
    setProblem(undefined);
    try {
      if (previous) await cancel(previous);
      if (left.current) return;
      const next = await store.signInStart(host, runtimeID);
      if (left.current) {
        await cancel(next);
        return;
      }
      currentStep.current = next;
      setStep(next);
    } catch (e) {
      if (!left.current) setProblem(describe(e));
    } finally {
      startingNow.current = false;
      setStarting(false);
    }
  };
  useEffect(() => { if (!byKey) void start(); }, [byKey]);

  // A sign-in left waiting is stopped on the machine.
  const cancelOpen = () => {
    const previous = currentStep.current;
    currentStep.current = undefined;
    if (previous) void cancel(previous);
  };
  const leave = () => {
    left.current = true;
    cancelOpen();
    close();
  };
  useEffect(() => () => {
    left.current = true;
    cancelOpen();
  }, []);
  const run = async (work: Promise<void>, codeStep?: RuntimeSignInStep) => {
    const finishing = attempt.current;
    setBusy(true);
    setProblem(undefined);
    try {
      await work;
      if (!left.current && attempt.current === finishing) {
        currentStep.current = undefined;
        close();
      }
    } catch (e) {
      if (left.current || attempt.current !== finishing) return;
      setProblem(codeStep ? words.codeFailed : describe(e));
      if (codeStep) {
        setStep(undefined);
        cancelOpen();
      }
    } finally {
      if (!left.current && attempt.current === finishing) setBusy(false);
    }
  };
  const finish = () => {
    if (step && step === currentStep.current && !step.wantsCode) void run(store.signInFinish(host, step.signInID, {}));
  };
  const useKey = () => run(store.signInKey(host, runtimeID, key));
  const switchWay = () => {
    if (startingNow.current || (step && receiving.current === step.signInID)) return;
    cancelOpen();
    setStep(undefined);
    setProblem(undefined);
    setByKey(!byKey);
  };
  const copy = (text: string, what: "link" | "code") => {
    void navigator.clipboard?.writeText(text).then(() => {
      if (step !== currentStep.current) return;
      setCopied(what);
      setCopies((n) => n + 1);
    }).catch(() => {});
  };
  // The link's checkmark stays 2 s after the last copy.
  useEffect(() => {
    if (copied !== "link") return undefined;
    const timer = setTimeout(() => setCopied(undefined), 2000);
    return () => clearTimeout(timer);
  }, [copied, copies]);
  // The code cannot be typed, only pasted: with the icon, or with ⌘V when the browser refuses the icon.
  const paste = async (read: () => string | Promise<string>) => {
    if (!step?.wantsCode || step !== currentStep.current || receiving.current === step.signInID) return;
    receiving.current = step.signInID;
    try {
      const code = (await read()).trim();
      if (step !== currentStep.current) return;
      setPasteRefused(false);
      if (code) await run(store.signInFinish(host, step.signInID, { code }), step);
    } catch {
      if (step === currentStep.current) setPasteRefused(true);
    } finally {
      if (receiving.current === step.signInID) receiving.current = undefined;
    }
  };
  const linkLabel = copied === "link" ? words.copied : words.copyLink;
  const title = words.title(runtimeName, machine);
  const ready = byKey ? key.trim() !== "" : step?.wantsCode === false;

  return (
    <Modal label={title} close={leave} modeless>
      <form class="sheet-body connect-sheet runtime-sign-in" onSubmit={(e) => { e.preventDefault(); if (ready && !busy) (byKey ? useKey : finish)(); }}>
        <h2>{title}</h2>
        {byKey ? (
          <div class="token-form">
            <label>{words.keyLabel}
              <input type="password" autocomplete="off" spellcheck={false} value={key}
                onInput={(e) => setKey((e.target as HTMLInputElement).value)} />
            </label>
            <p class="sheet-note">{words.keyNote(runtimeID)}</p>
          </div>
        ) : step ? (
          <>
            <p>{words.openLink}</p>
            <div class="sign-in-field">
              <a href={step.url} target="_blank" rel="noopener noreferrer" title={step.url}><span class="head">{step.url.slice(0, -linkTail)}</span><span>{step.url.slice(-linkTail)}</span></a>
              <button type="button" class="icon" title={linkLabel} aria-label={linkLabel} onClick={() => copy(step.url, "link")}>
                <Icon name={copied === "link" ? "check" : "copy"} />
              </button>
            </div>
            {step.userCode !== undefined ? (
              <>
                <p>{words.typeCode}</p>
                <p class="sign-in-code">
                  <code class="code-text" aria-label={words.codeLabel}>{step.userCode}</code>{" "}
                  <button type="button" onClick={() => copy(step.userCode!, "code")}>{copied === "code" ? words.copied : "Copy"}</button>
                </p>
                {words.deviceNote(runtimeID) && <p class="sheet-note">{words.deviceNote(runtimeID)}</p>}
              </>
            ) : step.wantsCode && (
              <div class="token-form">
                <p>{words.pasteCode}</p>
                <div class="sign-in-field">
                  <input type="password" aria-label={words.codeLabel} placeholder={words.codeLabel} readOnly autocomplete="off" spellcheck={false}
                    onPaste={(e) => {
                      e.preventDefault();
                      const text = e.clipboardData?.getData("text/plain") ?? "";
                      void paste(() => text);
                    }} />
                  <button type="button" class="icon" title={words.pasteCodeLabel} aria-label={words.pasteCodeLabel} disabled={busy} onClick={() => void paste(() => navigator.clipboard.readText())}>
                    <Icon name="clipboard-paste" />
                  </button>
                </div>
                {pasteRefused && <p class="sheet-note failure" role="alert">{words.pasteRefused}</p>}
              </div>
            )}
            {(step.userCode !== undefined || step.wantsCode) &&
              <p><button type="button" onClick={() => void start()}>{words.newCode}</button></p>}
          </>
        ) : !problem && <p class="sheet-note" role="status">{words.asking(runtimeName)}</p>}
        {problem && <p class="sheet-note failure" role="alert">{problem}</p>}
        <div class="sheet-actions">
          {words.offersKey(runtimeID) && <button type="button" class="link" onClick={switchWay} disabled={busy || starting}>{byKey ? words.useAccount : words.useKey}</button>}
          <button type="button" onClick={leave}>Cancel</button>
          {!byKey && !step && problem
            ? <button type="button" class="prominent" onClick={() => void start()}>Try Again</button>
            : <button type="submit" class="prominent" disabled={!ready || busy}>
              {busy ? words.signingIn : byKey || step?.wantsCode ? words.signIn : words.done}
            </button>}
        </div>
      </form>
    </Modal>
  );
}
