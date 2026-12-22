// PromptWords (Shared/UI/Chat/PromptPieces.swift), for the page's prompt bar (#254): what the
// empty field says, whether what is typed will wait, and Send's words.
import type { Agent, ElicitationRequest, PermissionRequest } from "../protocol/generated";

/** AgentState.hasTurnInFlight. */
export function hasTurnInFlight(agent: Agent): boolean {
  return agent.state === "starting" || agent.state === "running" || agent.state === "waitingOnUser";
}

export const askPlaceholder = "What do you want to do?";

/** PromptWords.placeholder: while it works, what happens to what is typed. */
export function promptPlaceholder(agent: Agent | undefined): string {
  if (!agent) return askPlaceholder;
  if (hasTurnInFlight(agent)) return "What do you want to do next?";
  // What is typed waits with it, and goes when it starts (#362).
  if (agent.state === "queued") return "Queued: what you type goes when it starts";
  return agent.state === "archived" ? "Say what next, and this comes back" : askPlaceholder;
}

/** ElicitationRequest.closesOnMessage: the person's message closes an agent's question form;
 * a secret, a hand-off and a link stay open (#7853). */
export function closesOnMessage(request: ElicitationRequest): boolean {
  return !request.secret && !request.handOff && "form" in request.mode;
}

/** PromptWords.willQueue: what is typed now will wait rather than go. With the agent's cards
 * (#7853), an agent held only by a question the message closes takes it now, as the answer;
 * a permission still holds the turn. */
export function willQueue(agent: Agent | undefined, permissions: readonly PermissionRequest[] = [],
  elicitations: readonly ElicitationRequest[] = []): boolean {
  if (!agent) return false;
  const queued = agent.queuedPrompts ?? [];
  if (agent.state === "waitingOnUser" && queued.length === 0
    && !permissions.some((p) => p.agentID === agent.id)
    && elicitations.some((e) => e.agentID === agent.id && closesOnMessage(e))) return false;
  return hasTurnInFlight(agent) || agent.state === "queued" || queued.length > 0;
}

export const stopHelp = "Stop this agent and stay on the chat";
/** OptionsNote's nothingOffered: the runtime named, as the window says it. */
export const nothingToAdjust = (runtime: string | undefined) => `${runtime ?? "This runtime"} has nothing to adjust.`;
export const sendLabel = (queues: boolean) => (queues ? "Queue" : "Send");
export const sendHelp = (queues: boolean) => (queues ? "Queue this, to go when the turn ends" : "Send");

/** PromptReturn (AgentsKitCore), the same rule in every client (#377): Return sends, and
 * Shift-Return and Option-Return are a line break (#1514). On a touch screen it is the Remote's on-screen
 * keyboard instead (#543): with no Option key, Return is a line break and Send is the button. */
export function returnAction(key: { altKey: boolean; shiftKey: boolean }, touch = onTouchScreen()): "send" | "lineBreak" {
  return touch || key.altKey || key.shiftKey ? "lineBreak" : "send";
}

/** A finger is the page's main pointer: a phone or tablet, likely with only the on-screen keyboard. */
export function onTouchScreen(): boolean {
  return typeof matchMedia === "function" && matchMedia("(pointer: coarse)").matches;
}

/** PromptComposerLayout (#10126): whether the prompt's words take two or more lines in the field
 * of the one-line row, so the actions go under them. `textWidth` is the words' width on one line,
 * `inlineWidth` the field's width in the one-line row; both come from the container, never from
 * the layout chosen, so the choice cannot go back and forth. Once stacked, it goes back to one row
 * only with `slack` to spare, so a word on the edge does not flip it at each letter. */
export function promptStacks(text: string, textWidth: number, inlineWidth: number, wasStacked: boolean, slack = 16): boolean {
  if (text.includes("\n")) return true;
  return textWidth > inlineWidth - (wasStacked ? slack : 0);
}
