// One request to the person in Needs You (#3864): a question, a secret or a step an agent asked,
// as the window's and the Remote's RequestRowLabel (Shared/UI/ApprovalViews.swift). Its title is
// what is asked; its help text, the kind, who asked it and how many sessions it blocks; its time,
// how long it has waited. A press opens the session that asked it, where its card takes the answer.
// A secret's use (#4017) has no card: its title says which secret, its help text the asker and
// where the value goes, and its menu (a right click, a long press or the menu key) has Approve, Allow
// for This Session, Always Approve and Deny, as the window's and the Remote's menus have.
// A Linux machine's (#4149) opens the value only for an answer the page signs with its lock key;
// a page with none offers only Deny, and its help text says to answer on the Mac or the Remote.
// A terminal's agents-secret (#4179) has no session to open: a press opens its menu, with Approve,
// Approve for 1 Hour and Deny, and its help text says that Agents cannot tell a terminal from an agent.
// Its menu also has Later (#4236): In 1 Hour, 4 Hours, 8 Hours, 1 Day and At My Mac, as the window's
// RequestLaterMenu. In Needs You's Later group the row is grey, its help text starts with when it
// comes back, and its menu has Bring Back Now before Later again.
import type { Request as PersonRequest, RequestKind } from "../protocol/generated";
import type { Store } from "../model/store";
import { fromWireDate } from "../protocol/dates";
import { go } from "../route";
import { holdForMenu, isMenuKey, openContextMenu, type MenuItem } from "./ContextMenu";
import { backWords, isDeferred, laters, laterWords } from "../model/later";
import { QuietRow } from "./QuietRow";
import { quietHelp } from "../model/rowDot";
import { answerElsewhere, isTerminalRequest, secretUseActions, secretUseOf, secretUseSigns, secretUseTitle, secretUseWhere, secretUseWords } from "../model/secretUse";

const kindWords: Record<RequestKind, string> = {
  decide: "Question", approve: "Approval", account: "Account", step: "Step for you", secret: "Secret",
};

/** The help text: the kind, the asker, and how many it blocks when more than one. */
export function requestLine(request: PersonRequest, asker: string | undefined): string {
  const blocks = Math.max(request.waiters.length, request.askedBy === undefined ? 0 : 1);
  const use = secretUseOf(request);
  return [...(use ? [asker, secretUseWhere(use)] : [kindWords[request.kind], asker]), blocks > 1 ? `blocks ${blocks} sessions` : undefined]
    .filter(Boolean).join(" · ");
}

export function RequestRow({ store, host, folder, request, place, chosen }: {
  store: Store; host: string; folder: string; request: PersonRequest; place: string; chosen: boolean;
}) {
  const asker = request.askedBy as string;
  const since = fromWireDate(request.askedAt);
  const askerTitle = store.agent(host, asker)?.title;
  const use = secretUseOf(request);
  const unsigned = !!use && secretUseSigns(use, "once") && !store.machineLock.canSign();
  const later = isDeferred(request);
  const asked = unsigned ? `${requestLine(request, askerTitle)} · ${answerElsewhere}` : requestLine(request, askerTitle);
  const line = later ? `${backWords(request.deferred!)} · ${asked}` : asked;
  const terminal = isTerminalRequest(request);
  const open = () => go({ host, folder, session: asker });
  const menu = (): MenuItem[] => [
    ...(use ? secretUseActions(use).filter((action) => !unsigned || !secretUseSigns(use, action)).map((action) => ({
      label: secretUseWords[action], run: () => void store.answerSecretUse(host, request.id, action, use),
    })) : []),
    ...(terminal ? [] : [{ label: "Open Session", run: open }]),
    ...(later ? [{ label: "Bring Back Now", run: () => void store.undeferRequest(host, request.id) }] : []),
    ...laters.map((choice) => ({ label: laterWords[choice],
      help: choice === "atMac" ? "Out of Needs You until you are next at the Mac" : "Out of Needs You until then",
      run: () => void store.deferRequest(host, request.id, choice) })),
  ];
  return (
    <div class="nav-item">
      <QuietRow kind="session approval" title={use ? secretUseTitle(use) : request.title} dot={later ? "idle" : "attention"}
        chosen={chosen} onClick={terminal ? (e) => openContextMenu(e, menu()) : open}
        help={quietHelp(later ? "idle" : "attention", later ? "In Later" : "Waiting for your answer", line, place, since.toLocaleString())}
        onContextMenu={(e) => openContextMenu(e, menu())}
        onKeyDown={(e) => { if (isMenuKey(e)) openContextMenu(e, menu()); }} {...holdForMenu(menu)} />
    </div>
  );
}
