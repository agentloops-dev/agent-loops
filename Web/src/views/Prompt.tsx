// The prompt (071 FR-025): text and attachments, dropped, pasted or picked, sent as the Remote
// sends them (PhoneAttachment's rules), with the draft kept per session across a reload (#254).
// Return sends; Shift-Return and Option-Return are a new line, as in the window (#377, #1514). While the agent works and nothing
// is typed, Send is Stop; what is typed then is queued, and Send says so. The agent's suggestion
// is the empty field's placeholder, taken with Tab and put away with Escape, as the window's.
//
// Laid out as the window's PromptBar (#108, #10093, #10126): work refs above the box; attachments
// above the field; Attach, the field and the one action (Send, Stop or Queue) in one row while the
// words take one line, the action row under the words once they take two; where it works and the
// runtime under the box. The runtime's menus stay under that.
//
// A `/` at the start of a word lists the runtime's commands, and an `@` the files the host finds
// under the agent's folders (#255), over the field as the window's CommandList and MentionList:
// arrows move, Return or Tab takes one, Escape puts the list away for that word.
import { giveBackInto, quoteInto } from "../model/promptQuote";
import { recall } from "../model/promptHistory";
import { carryOnOffers } from "../model/carryOn";
import { useSignal } from "@preact/signals";
import { useEffect, useLayoutEffect, useRef } from "preact/hooks";
import type { ComponentChildren } from "preact";
import type { ACPPromptCapabilities, Attachment, FileMentionDTO, SlashCommand, SuggestedPrompt, UUID } from "../protocol/generated";
import { onTouchScreen, promptStacks, returnAction, sendHelp, sendLabel, stopHelp } from "../model/promptWords";
import { tellingWords, type AgentAct, type Store } from "../model/store";
import { attach, pastedFiles, pastedWords, refusal, totalRefusal } from "../model/attachments";
import { Telling } from "./Telling";
import { commandQuery, completeCommand, completeMention, fileName, fileURL, matchingCommands, mentionQuery } from "../model/completions";
import { Icon } from "./Icon";
import { MarkPicture } from "./MarkPicture";
import { marked, pageColours, type MarkedPicture, type PictureMark } from "../model/pictureMark";

/** A word typed quickly is one question to the host, not six, as the Remote's. */
const mentionPause = 150;

/** Measures the words on one line, in the field's font (#10126). */
let measurer: CanvasRenderingContext2D | null | undefined;
function oneLineWidth(words: string, field: HTMLTextAreaElement): number {
  measurer ??= document.createElement("canvas").getContext("2d");
  if (!measurer || !words) return 0;
  const style = getComputedStyle(field);
  measurer.font = style.font;
  return measurer.measureText(words).width + (parseFloat(style.paddingLeft) || 0) + (parseFloat(style.paddingRight) || 0);
}

export function Prompt({ store, draftKey, placeholder, capabilities, runtimeName, onAttachments, disabled, send, recipient, starting = false, focusFirst = false, where, runtime, charge, workRefs, context, notice, onTyping, children,
  stop, acting, queues = false, suggestion, commands = [], findFiles, sent = [], carryOn }: {
  store: Store;
  /** Where the draft is kept: a session, or a new-agent form. */
  draftKey: string;
  placeholder: string;
  capabilities: ACPPromptCapabilities | undefined;
  /** The runtime a refusal names (#3162): on Auto, the one it would pick now. */
  runtimeName?: string | undefined;
  /** What is attached moved: Auto's preview picks a runtime that takes it (#3162). */
  onAttachments?: ((attachments: Attachment[]) => void) | undefined;
  disabled: boolean;
  /** Sending and attaching are off; typing never is. */
  /** Answers whether it went, so a refused prompt keeps what was typed. */
  send: (text: string, attachments: Attachment[]) => Promise<boolean>;
  /** Who it goes to, as the pending mark says it (#87). */
  recipient: string;
  /** A new session's bar: what is typed stays, held, until the agent exists (#87). */
  starting?: boolean;
  /** A new session's form (#5845): the prompt takes the first focus, not the labels field or a pill above it, so a
   * person can type at once. Not on a touch screen, where the focus would raise the keyboard over the form. */
  focusFirst?: boolean;
  /** Where it works: in the row under the input, on the left, before and after it starts (#10093). */
  where?: ComponentChildren;
  /** The runtime and its options: in that row, on the right, before Send. */
  runtime?: ComponentChildren;
  /** A line over the input, such as why it waits for a place (#8318). */
  notice?: ComponentChildren;
  charge?: ComponentChildren;
  workRefs?: ComponentChildren;
  context?: ComponentChildren;
  /** The menus, or what is said in their place: under the input. */
  children?: ComponentChildren;
  /** Something was typed: a prompt is coming, so its runtime can start now (#183). */
  onTyping?: () => void;
  /** While the agent works: Send is this, with nothing typed (#254). */
  stop?: (() => void) | undefined;
  /** What is on its way to this agent (#87): Stop turns while it is a stop, and is held while it is anything else. */
  acting?: AgentAct | undefined;
  /** What is typed now will wait for the turn to end. */
  queues?: boolean;
  /** What the agent offers to be asked next (031). */
  suggestion?: SuggestedPrompt | undefined;
  /** The stop that puts "Carry on" in an empty bar (`carryOnStop`): set while an error stopped the agent. */
  carryOn?: string | undefined;
  /** What the runtime takes after a slash: the agent's, or the new session's draft's. */
  commands?: readonly SlashCommand[] | undefined;
  /** Files under the agent's folders matching what follows an `@`, found by its host. */
  findFiles?: ((term: string) => Promise<FileMentionDTO[]>) | undefined;
  /** The prompts the person sent in this session, oldest first: what Up gives back (#1551). */
  sent?: readonly string[];
}) {
  const kept = store.drafts.get(draftKey);
  const text = useSignal(kept?.text ?? "");
  const attachments = useSignal<Attachment[]>(kept?.attachments ?? []);
  const said = useSignal<string | null>(null);
  const sending = useSignal(false);
  const picker = useRef<HTMLInputElement>(null);
  const field = useRef<HTMLTextAreaElement>(null);
  // Escape puts the suggestion away until the agent offers another.
  const dismissed = useSignal<string | null>(null);
  const mentions = useSignal<FileMentionDTO[]>([]);
  const selected = useSignal(0);
  /** How far back Up has gone through `sent`; null at the bar's own text (#1551). */
  const recalled = useSignal<number | null>(null);
  // The word whose list Escape put away; typing on brings it back.
  const putAway = useSignal<string | null>(null);
  const search = useRef(0);

  // One visible line: Attach, the field and the actions in one row; two or more, the actions
  // under the words in the same box (#10126). Counted at the field's width in the one-line row,
  // worked out from the box and the buttons, never from the layout chosen.
  const compose = useRef<HTMLDivElement>(null);
  const attachButton = useRef<HTMLButtonElement>(null);
  const actions = useRef<HTMLDivElement>(null);
  const stacked = useSignal(false);
  const measure = () => {
    const box = compose.current;
    const element = field.current;
    if (!box || !element) return;
    const gap = parseFloat(getComputedStyle(box).columnGap) || 0;
    const inline = box.clientWidth - (attachButton.current?.offsetWidth ?? 0) - (actions.current?.offsetWidth ?? 0) - gap * 2;
    const words = text.value || element.placeholder;
    stacked.value = promptStacks(words, oneLineWidth(words, element), inline, stacked.value);
  };

  useLayoutEffect(() => {
    measure();
    const element = field.current;
    if (!element) return;
    element.style.height = "auto";
    element.style.height = `${element.scrollHeight}px`;
  });

  useEffect(() => {
    const box = compose.current;
    if (!box || typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(() => measure());
    observer.observe(box);
    return () => observer.disconnect();
  }, []);

  const command = commandQuery(text.value);
  const matching = command ? matchingCommands(command.term, commands) : [];
  const mention = mentionQuery(text.value);
  const listing: "commands" | "mentions" | null =
    command && matching.length && putAway.value !== `/${command.term}` ? "commands"
    : mention && mentions.value.length && putAway.value !== `@${mention.term}` ? "mentions"
    : null;
  const offered = !listing && suggestion && dismissed.value !== suggestion.id && text.value === "" ? suggestion : undefined;
  // A different word, or none, ends what Escape put away, so the same word typed again lists again.
  const word = command ? `/${command.term}` : mention ? `@${mention.term}` : null;
  if (putAway.value !== null && putAway.value !== word) putAway.value = null;

  useEffect(() => {
    const turn = ++search.current;
    const term = mention?.term ?? "";
    if (!findFiles || !term) {
      mentions.value = [];
      return;
    }
    const timer = setTimeout(() => {
      void findFiles(term).then((found) => {
        if (search.current === turn) mentions.value = found;
      }, () => {
        if (search.current === turn) mentions.value = [];
      });
    }, mentionPause);
    return () => clearTimeout(timer);
  }, [mention?.term, findFiles]);

  useEffect(() => {
    const draft = store.drafts.get(draftKey);
    text.value = draft?.text ?? "";
    attachments.value = draft?.attachments ?? [];
    said.value = null;
    putAway.value = null;
  }, [draftKey]);

  const keep = () => store.drafts.set(draftKey, { text: text.value, attachments: attachments.value });

  // After an error stop, "Carry on" waits in an empty bar, once for each stop, as in the window.
  // After the draft above, so what is typed is never written over.
  useEffect(() => {
    const words = carryOnOffers.words(carryOn, text.value);
    if (words === null) return;
    text.value = words;
    keep();
  }, [carryOn, draftKey]);

  // Words offered from elsewhere in the chat (#1552): they land in the field, unsent, after what
  // is typed, never over it (#1665).
  const given = store.offeredPrompt.value;
  useEffect(() => {
    if (!given || given.draftKey !== draftKey) return;
    text.value = giveBackInto(given.text, text.value);
    keep();
    store.offeredPrompt.value = null;
  }, [given, draftKey]);
  // The first focus (#5845): `autofocus` for a dialog's showModal, which runs after this and would otherwise focus
  // its first control; the focus here for a page, which has no showModal.
  const takesFocus = focusFirst && !onTouchScreen();
  useEffect(() => { if (takesFocus) field.current?.focus(); }, []);
  // Quote in Prompt (#1553): added after what is typed, the caret after it.
  const quoted = store.offeredQuote.value;
  useEffect(() => {
    if (!quoted || quoted.draftKey !== draftKey) return;
    text.value = quoteInto(quoted.words, text.value);
    keep();
    store.offeredQuote.value = null;
    const el = field.current;
    if (el) {
      el.focus();
      requestAnimationFrame(() => el.setSelectionRange(el.value.length, el.value.length));
    }
  }, [quoted, draftKey]);

  const take = async (files: Iterable<File>) => {
    for (const file of files) {
      const made = await attach(file, store.hasMac.value);
      if ("ok" in made) {
        attachments.value = [...attachments.value, made.ok];
        said.value = null;
      } else {
        said.value = made.refused;
      }
    }
    keep();
  };

  /** Takes the chosen command or file into the field; a file goes with the words as the host's own path. */
  const accept = (index: number) => {
    if (listing === "commands" && command) {
      const chosen = matching[index];
      if (chosen) text.value = completeCommand(text.value, command, chosen);
    } else if (listing === "mentions" && mention) {
      const chosen = mentions.value[index];
      if (!chosen) return;
      const name = fileName(chosen.path);
      text.value = completeMention(text.value, mention, name);
      attachments.value = [...attachments.value, {
        id: crypto.randomUUID().toUpperCase() as UUID,
        block: { type: "resource_link", uri: fileURL(chosen.path), name },
        displayName: name,
      }];
      mentions.value = [];
    }
    selected.value = 0;
    keep();
  };
  const listLength = listing === "commands" ? matching.length : listing === "mentions" ? mentions.value.length : 0;
  const chosenIndex = Math.min(selected.value, Math.max(0, listLength - 1));

  /** The picture whose mark is being made or changed (#8797), and each marked picture as it was
   * attached, by its id. */
  const marking = useSignal<Attachment | null>(null);
  const originals = useSignal<Record<string, MarkedPicture>>({});
  /** Draws `mark` on a copy of `original` and sends the copy in its place; null puts the original back. */
  const setMark = async (original: Attachment, mark: PictureMark | null) => {
    const copy = mark ? await marked(original, mark, pageColours()) : original;
    if (!copy) {
      said.value = `${original.displayName} could not be marked.`;
      return;
    }
    const kept = { ...originals.value };
    if (mark) kept[original.id] = { original, mark }; else delete kept[original.id];
    originals.value = kept;
    attachments.value = attachments.value.map((a) => (a.id === original.id ? copy : a));
    keep();
  };
  const tooMuch = totalRefusal(attachments.value);
  const refused = attachments.value.map((a) => refusal(a, capabilities, runtimeName, store.hasMac.value)).find((r) => r !== null) ?? null;
  useEffect(() => { onAttachments?.(attachments.value); }, [attachments.value]);
  const canSend = !disabled && !sending.value && text.value.trim() !== "" && !tooMuch && !refused;

  /**
   * A prompt to an agent leaves the field at once, so sending feels immediate, and is given back
   * if it did not go and nothing new was typed. A new session has no chat to show it in, so its
   * words stay in the held field under "Starting — telling your Mac" until it exists (#87).
   */
  const submit = async () => {
    if (!canSend) return;
    // On a phone or tablet the keyboard goes, as the Remote's does (#2091); a desktop keeps focus.
    if (onTouchScreen()) field.current?.blur();
    const outgoing = text.value.trim();
    const going = attachments.value;
    if (!starting) {
      text.value = "";
      attachments.value = [];
      store.drafts.delete(draftKey);
    }
    sending.value = true;
    const went = await send(outgoing, going);
    sending.value = false;
    if (starting && went) {
      text.value = "";
      attachments.value = [];
      store.drafts.delete(draftKey);
    } else if (!starting && !went && text.value === "" && attachments.value.length === 0) {
      text.value = outgoing;
      attachments.value = going;
      keep();
    }
  };

  return (
    <div class="bar">
      {(starting || charge || workRefs || context) && <div class="start-billing">{workRefs}{context}{charge}</div>}
      {notice && <div class="bar-notice">{notice}</div>}
      {/* A start can take seconds; a send has only the spinner in the button, whose label says it (#5856). */}
      {sending.value && starting && <Telling recipient={recipient} doing="Starting" />}
      <div class={`prompt${disabled ? " off" : ""}`}
        onDragOver={(e) => { e.preventDefault(); }}
        onDrop={(e) => {
          e.preventDefault();
          if (!disabled && e.dataTransfer?.files.length) void take(Array.from(e.dataTransfer.files));
        }}>
        {attachments.value.length > 0 && (
          <ul class="attachments" aria-label="Attached">
            {attachments.value.map((attachment) => {
              const why = refusal(attachment, capabilities, runtimeName, store.hasMac.value);
              return (
                <li key={attachment.id}>
                  <span><Icon name={attachment.block.type === "image" ? "image" : "file"} /> {attachment.displayName}</span>
                  {attachment.block.type === "image" && (() => {
                    const words = `${originals.value[attachment.id] ? "Change the mark on" : "Mark a region of"} ${attachment.displayName}`;
                    return (
                      <button class={originals.value[attachment.id] ? "mark marked" : "mark"} aria-label={words} title={words} disabled={disabled}
                        onClick={() => { marking.value = attachment; }}><Icon name="pencil" /></button>
                    );
                  })()}
                  <button class="remove" aria-label={`Remove ${attachment.displayName}`}
                    onClick={() => { attachments.value = attachments.value.filter((a) => a.id !== attachment.id); keep(); }}>×</button>
                  {why && <span class="failure small">{why}</span>}
                </li>
              );
            })}
          </ul>
        )}
        {marking.value && (() => {
          const picture = marking.value;
          const kept = originals.value[picture.id];
          return (
            <MarkPicture original={kept?.original ?? picture} mark={kept?.mark}
              done={(mark) => { void setMark(kept?.original ?? picture, mark); }} close={() => { marking.value = null; }} />
          );
        })()}
        {listing === "commands" && (
          <ul class="completions" role="listbox" aria-label="Commands">
            {matching.map((c, i) => (
              <li key={c.name} role="option" aria-selected={i === chosenIndex} class={i === chosenIndex ? "chosen" : ""}
                ref={(el) => { if (el && i === chosenIndex) el.scrollIntoView({ block: "nearest" }); }}
                onMouseDown={(e) => { e.preventDefault(); accept(i); }}>
                <code>/{c.name}</code>
                {c.inputHint && <code class="quiet">{c.inputHint}</code>}
                {c.description && <span class="quiet small">{c.description}</span>}
              </li>
            ))}
          </ul>
        )}
        {listing === "mentions" && (
          <ul class="completions" role="listbox" aria-label="Files">
            {mentions.value.map((m, i) => (
              <li key={m.path} role="option" aria-selected={i === chosenIndex} class={i === chosenIndex ? "chosen" : ""}
                ref={(el) => { if (el && i === chosenIndex) el.scrollIntoView({ block: "nearest" }); }}
                onMouseDown={(e) => { e.preventDefault(); accept(i); }}>
                <span>{fileName(m.path)}</span>
                <span class="quiet small">{m.relativePath}</span>
              </li>
            ))}
          </ul>
        )}
        {/* One row, or the actions under the words (#10126): the same elements in both, so the field keeps focus. */}
        <div ref={compose} class={`prompt-compose${stacked.value ? " stacked" : ""}`}>
          <button ref={attachButton} class="icon attach" aria-label="Attach" title="Attach a picture or a text file" disabled={disabled}
            onClick={() => picker.current?.click()}><Icon name="paperclip" /></button>
          <input ref={picker} type="file" multiple hidden onChange={(e) => {
            const input = e.currentTarget as HTMLInputElement;
            if (input.files) void take(Array.from(input.files));
            input.value = "";
          }} />
          <div class="prompt-field">
            {/* Never disabled: what is typed while the link is down is kept and sent once it's back (US7). */}
            <textarea ref={field} aria-label="Prompt" autoFocus={takesFocus} enterkeyhint={onTouchScreen() ? "enter" : "send"} placeholder={offered ? `${offered.prompt}  (Tab)` : placeholder} rows={1} value={text.value}
              readOnly={starting && sending.value}
              onInput={(e) => {
                text.value = (e.currentTarget as HTMLTextAreaElement).value;
                selected.value = 0;
                keep();
                if (text.value) onTyping?.();
              }}
              onKeyDown={(e) => {
                const field = e.currentTarget as HTMLTextAreaElement;
                if (listing && !e.isComposing) {
                  // While the list is up, Return takes the command rather than sending a half-typed one.
                  if ((e.key === "Enter" && returnAction(e) === "send") || (e.key === "Tab" && !e.shiftKey)) {
                    e.preventDefault();
                    accept(chosenIndex);
                    return;
                  }
                  if (e.key === "ArrowDown" || e.key === "ArrowUp") {
                    e.preventDefault();
                    selected.value = Math.max(0, Math.min(listLength - 1, chosenIndex + (e.key === "ArrowDown" ? 1 : -1)));
                    return;
                  }
                  if (e.key === "Escape") {
                    e.preventDefault();
                    putAway.value = listing === "commands" ? `/${command?.term}` : `@${mention?.term}`;
                    return;
                  }
                }
                // The prompts sent before, as a terminal gives back its commands (#1551).
                const step = (e.key === "ArrowUp" || e.key === "ArrowDown") && !e.isComposing && !e.shiftKey && !e.altKey && !e.metaKey && !e.ctrlKey
                  ? recall(e.key === "ArrowUp" ? "up" : "down", text.value, sent, recalled.value) : null;
                if (step) {
                  e.preventDefault();
                  text.value = step.text;
                  recalled.value = step.at;
                  keep();
                  return;
                }
                if (e.key === "Enter" && !e.isComposing) {
                  e.preventDefault();
                  if (returnAction(e) === "send") {
                    void submit();
                  } else if (!field.readOnly) {
                    // Put in by hand: not every browser breaks the line for Option- or Shift-Return itself.
                    field.setRangeText("\n", field.selectionStart, field.selectionEnd, "end");
                    text.value = field.value;
                    keep();
                  }
                } else if (e.key === "Tab" && !e.shiftKey && offered) {
                  // Taken into the field, not sent: sending it is still the person's move.
                  e.preventDefault();
                  text.value = offered.prompt;
                  keep();
                } else if (e.key === "Escape" && offered) {
                  dismissed.value = offered.id;
                }
              }}
              onPaste={(e) => {
                // Pictures and files attach, as dropped or picked ones do (#396); words copied with
                // them still go into the field, so the paste is only held back when there are none.
                const files = pastedFiles(e.clipboardData);
                if (files.length && !disabled) {
                  if (!pastedWords(e.clipboardData)) e.preventDefault();
                  void take(files);
                }
              }} />
          </div>
          <div ref={actions} class="prompt-actions">
            {/* Bright while its own spinner turns, as the answer that went stays bright on the cards (#86). */}
            {stop && !sending.value && text.value.trim() === "" && attachments.value.length === 0 ? (
              // The one way to stop it, where Send is, as PromptWords.stopSymbol (#254).
              <button class={`send stop${acting === "agents/stop" ? " going" : ""}`} aria-label="Stop"
                title={acting === "agents/stop" ? tellingWords("Stopping", recipient) : stopHelp}
                disabled={disabled || (!!acting && acting !== "agents/stop")} onClick={stop}>
                {acting === "agents/stop" ? <span class="spinner" aria-hidden="true" /> : <Icon name="circle-stop" />}
              </button>
            ) : (
              <button class={`send${sending.value ? " going" : ""}`} aria-label={sending.value ? tellingLabel(starting, recipient) : sendLabel(queues)}
                title={`${sendHelp(queues)} (Return)`} disabled={!canSend && !sending.value} onClick={() => void submit()}>
                {sending.value ? <span class="spinner" aria-hidden="true" /> : <Icon name={queues ? "list-end" : "arrow-up"} />}
              </button>
            )}
          </div>
        </div>
      </div>
      {/* Under the box, the same before and after it starts (#10093, #10126): where on the left, the runtime on the right. */}
      {(where || runtime) && (
        <div class="prompt-under">
          {where && <div class="start-placement">{where}</div>}
          {runtime && <div class="start-runtime">{runtime}</div>}
        </div>
      )}
      {(said.value || tooMuch) && <p class="failure small" role="status">{said.value ?? tooMuch}</p>}
      {children && <div class="bar-foot">{children}</div>}
    </div>
  );
}

function tellingLabel(starting: boolean, recipient: string): string {
  return `${starting ? "Starting" : "Sending"} — telling ${recipient}`;
}
