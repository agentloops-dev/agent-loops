// The guided AWS EC2 set-up's sheet on the web (#7804), as the window's AWSSetupSheet (#7802):
// Connect, then Choose a machine, then Set up, in one sheet. Add a Provider ▸ AWS EC2 Instances
// opens it at Connect; Reconnect… and Use a Role… on the card open it at Connect for that
// provider; New Machine… on a guided AWS provider opens it at Choose a machine.
import { useState } from "preact/hooks";
import type { ProviderSummary } from "../protocol/generated";
import type { Store } from "../model/store";
import { awsWords as words } from "../model/awsSetup";
import { AWSConnect } from "./AWSConnect";
import { AWSNewMachine } from "./AWSNewMachine";
import { Modal } from "./Modal";

export type AWSStart = { kind: "connect"; reconnecting?: ProviderSummary | undefined } | { kind: "choose"; provider: string };

/** The steps, without a sheet of their own: Add a Provider draws them in its sheet. */
export function AWSSetupSteps({ store, start, back, manual, close }: {
  store: Store; start: AWSStart; back?: (() => void) | undefined; manual?: (() => void) | undefined; close: () => void;
}) {
  const [step, setStep] = useState<AWSStart>(start);
  if (step.kind === "connect") {
    return <AWSConnect store={store} reconnecting={step.reconnecting} back={back} manual={manual} cancel={close}
      done={(id) => (id ? setStep({ kind: "choose", provider: id }) : close())} />;
  }
  return <AWSNewMachine store={store} provider={step.provider} close={close} reconnect={(p) => setStep({ kind: "connect", reconnecting: p })} />;
}

export function AWSSetupSheet({ store, start, close }: { store: Store; start: AWSStart; close: () => void }) {
  const label = start.kind === "connect" ? (start.reconnecting ? `Connect ${start.reconnecting.name} with a Role` : `Add ${words.title}`) : words.newMachine;
  return (
    <Modal label={label} close={close}>
      <div class="sheet-body connect-sheet provider-sheet">
        <AWSSetupSteps store={store} start={start} close={close} />
      </div>
    </Modal>
  );
}
