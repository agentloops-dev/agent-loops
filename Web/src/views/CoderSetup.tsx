// The guided Coder set-up's sheet on the web (#7805), as the window's CoderSetupSheet (#7801):
// Connect, then Choose a machine, then Set up, in one sheet. Add a Provider ▸ Coder Workspaces
// opens it at Connect; Reconnect… on the card opens it at Connect for that provider; New
// Machine… on a guided Coder provider opens it at Choose a machine.
import { useState } from "preact/hooks";
import type { ProviderSummary } from "../protocol/generated";
import type { Store } from "../model/store";
import { coderWords as words } from "../model/coderSetup";
import { CoderConnect } from "./CoderConnect";
import { CoderNewMachine } from "./CoderNewMachine";
import { Modal } from "./Modal";

export type CoderStart = { kind: "connect"; reconnecting?: ProviderSummary | undefined } | { kind: "choose"; provider: string };

/** The steps, without a sheet of their own: Add a Provider draws them in its sheet. */
export function CoderSetupSteps({ store, start, back, close }: { store: Store; start: CoderStart; back?: (() => void) | undefined; close: () => void }) {
  const [step, setStep] = useState<CoderStart>(start);
  if (step.kind === "connect") {
    return <CoderConnect store={store} reconnecting={step.reconnecting} back={back} cancel={close}
      done={(id) => (id ? setStep({ kind: "choose", provider: id }) : close())} />;
  }
  return <CoderNewMachine store={store} provider={step.provider} close={close} reconnect={(p) => setStep({ kind: "connect", reconnecting: p })} />;
}

export function CoderSetupSheet({ store, start, close }: { store: Store; start: CoderStart; close: () => void }) {
  const label = start.kind === "connect" ? (start.reconnecting ? `Reconnect ${start.reconnecting.name}` : `Add ${words.title}`) : words.newMachine;
  return (
    <Modal label={label} close={close}>
      <div class="sheet-body connect-sheet provider-sheet">
        <CoderSetupSteps store={store} start={start} close={close} />
      </div>
    </Modal>
  );
}
