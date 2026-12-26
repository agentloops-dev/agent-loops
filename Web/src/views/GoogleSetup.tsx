// The guided Google Compute Engine set-up's sheet on the web (#7803), as the window's
// GoogleSetupSheet (#7800): Connect, then Choose a machine, then Set up, in one sheet. Add a
// Provider ▸ Google Compute Engine VMs opens it at Connect; Reconnect… on the card opens it at
// Connect for that provider; New Machine… on a guided Google provider opens it at Choose a machine.
import { useState } from "preact/hooks";
import type { ProviderSummary } from "../protocol/generated";
import type { Store } from "../model/store";
import { googleWords as words } from "../model/googleSetup";
import { GoogleConnect } from "./GoogleConnect";
import { GoogleNewMachine } from "./GoogleNewMachine";
import { Modal } from "./Modal";

export type GoogleStart = { kind: "connect"; reconnecting?: ProviderSummary | undefined } | { kind: "choose"; provider: string };

/** The steps, without a sheet of their own: Add a Provider draws them in its sheet. */
export function GoogleSetupSteps({ store, start, back, close }: { store: Store; start: GoogleStart; back?: (() => void) | undefined; close: () => void }) {
  const [step, setStep] = useState<GoogleStart>(start);
  if (step.kind === "connect") {
    return <GoogleConnect store={store} reconnecting={step.reconnecting} back={back} cancel={close}
      done={(id) => (id ? setStep({ kind: "choose", provider: id }) : close())} />;
  }
  return <GoogleNewMachine store={store} provider={step.provider} close={close} reconnect={(p) => setStep({ kind: "connect", reconnecting: p })} />;
}

export function GoogleSetupSheet({ store, start, close }: { store: Store; start: GoogleStart; close: () => void }) {
  const label = start.kind === "connect" ? (start.reconnecting ? `Reconnect ${start.reconnecting.name}` : `Add ${words.title}`) : words.newMachine;
  return (
    <Modal label={label} close={close}>
      <div class="sheet-body connect-sheet provider-sheet">
        <GoogleSetupSteps store={store} start={start} close={close} />
      </div>
    </Modal>
  );
}
