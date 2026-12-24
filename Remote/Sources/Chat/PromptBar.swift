import AgentsKitCore
import SwiftUI

/// What you type to the agent, and everything the Mac puts around it (033).
///
/// This used to be much less than the Mac's bar, on purpose: a field, a send button,
/// and the one suggestion. Starting an agent is still its own screen (029). But talking
/// to one is now the same as on the Mac, from top to bottom: where it is working, how
/// full it is and what runs it; the cost limit when it has been reached; what is
/// attached; the runtime's commands and the Mac's files; then one outlined composer with
/// its field beside Dictate and Voice, and the pills between Attach and Send.
///
/// Two things differ, both because this is a touch screen. The suggestion is a chip
/// rather than the field's placeholder (031), and a touched file opens the change in a
/// sheet. An iPad with a keyboard gets the Mac's keys.
struct PromptBar: View {
    @Environment(RemoteModel.self) private var model
    /// Set in a scene of its own (#888): its session, not the selection.
    @Environment(\.poppedChat) private var popped
    @Environment(\.scenePhase) private var scenePhase
    let agent: Agent
    /// A question or a form is floating above. The bar keeps to its field row while it
    /// is not being typed in, so the question has the room.
    var isQuestionUp = false

    @State private var text = ""
    /// How far back Up has gone through the prompts sent here; nil at the prompt bar's
    /// own text (#1551).
    @State private var recalled: Int?
    /// The prompts the person sent in this chat, oldest first: what Up gives back.
    private var sentPrompts: [String] { model.page(popped).sentPrompts }
    /// Where the cursor is in `text`, so dictation can write there rather than at the
    /// end (#427).
    @State private var selection: TextSelection?
    @State private var attachments: [Attachment] = []
    /// Why something picked could not be attached, said where it was picked.
    @State private var attachRefusal: String?
    @State private var dictation = Dictation()
    /// Set when the list is put away, so it stays away until the word changes.
    @State private var dismissedCommandTerm: String?
    @State private var selectedCommand = 0
    @State private var mentions: [FileMention] = []
    @State private var mentionSearch: Task<Void, Never>?
    @State private var selectedMention = 0
    @State private var dismissedMentionTerm: String?
    @State private var dismissedSuggestions = false
    /// A draft came back without something it held by value — a picture too large to
    /// keep — and the bar says so until the next thing is sent (025 US5).
    @State private var draftLostSomething = false
    /// Prompts this bar has sent that the Mac has not yet taken (#87). The send button
    /// spins meanwhile; past a beat, the bar says so in words too, as the Mac's does.
    @State private var sending = 0
    @FocusState private var focused: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            // Work refs, context and Charge to above the field.
            HStack(spacing: Paper.Space.s) {
                SessionWorkPills(refs: (agent.worksOn ?? []).map(\.ref), compact: true)
                Spacer(minLength: 0)
                ContextMeter(agent: agent)
                    .layoutPriority(1)
            }
            // Show why the session waits for a place (#8318).
            if let wait = agent.capacityWait {
                Text(SessionWorkRefs.waitWords(wait))
                    .appText(.fine)
                    .foregroundStyle(StateTint.warning.style(or: .primary))
                    .lineLimit(2)
            }
            // A field note (#4737), shown only while there is one: a kept line would cost the
            // phone's bar a line for ever.
            if let attachRefusal {
                FieldNote(text: attachRefusal)
            }
            if draftLostSomething {
                Text(PromptWords.draftLostSomething)
                    .appText(.fine)
                    .foregroundStyle(Paper.secondary)
            }
            if isCompleting {
                CommandList(commands: matchingCommands, selected: selectedCommand, choose: accept)
                    .transition(.opacity)
            }
            if isMentioning {
                MentionList(mentions: mentions, selected: selectedMention, choose: accept)
                    .transition(.opacity)
            }
            if let suggestion {
                SuggestionChip(prompt: suggestion, take: take)
                    .transition(.opacity)
            }
            VStack(alignment: .leading, spacing: Paper.Space.s) {
                field
            }
        }
        // The same column the transcript draws in, so the bar's edges track its edges
        // at every width, as on the Mac (FR-020, FR-021).
        .chatColumn()
        .padding(.vertical, Paper.Space.m)
        .animation(ResponseMotion.response, value: isCompleting)
        .animation(ResponseMotion.response, value: isMentioning)
        .task(id: agent.id) { await model.loadCostCentres() }
        .onAppear { restoreDraft() }
        .onChange(of: agent.id) { restoreDraft() }
        // After an error stop, "Carry on" waits in an empty bar, as on the Mac.
        .modifier(OffersCarryOn(text: $text, agent: agent))
        // Voice mode listens with its own dictation: this bar's stops, so the same words do
        // not go two ways (#2445).
        .onChange(of: VoiceMode.shared.isOn) { _, isOn in
            if isOn { dictation.stop() }
        }
        // Opened: its runtime starts now, so the reply does not wait for it (#183). Once
        // it has been on screen a moment, so paging past chats starts nothing (#202).
        .task(id: agent.id) {
            try? await Task.sleep(for: DaemonAPI.PrewarmRequest.openedAfter)
            guard !Task.isCancelled else { return }
            await model.prewarm(agent.id, .opened)
        }
        .onChange(of: text) {
            selectedCommand = 0
            selectedMention = 0
            if dismissedCommandTerm != commandQuery?.term { dismissedCommandTerm = nil }
            if dismissedMentionTerm != mentionQuery?.term { dismissedMentionTerm = nil }
            updateMentions()
            keepDraft()
            // Typed while dictating: theirs, and never written over (#427).
            dictation.edited(text)
            // Typing is a prompt coming (#183).
            if !text.isEmpty { Task { await model.prewarm(agent.id, .typing) } }
        }
        .onChange(of: selection) {
            if let range = DictationCursor.range(of: selection, in: text) { dictation.selected(range) }
        }
        .onChange(of: attachments) { keepDraft() }
        // A new one is a new turn's worth, so it comes back from having been dismissed.
        .onChange(of: agent.suggestedPrompts) { dismissedSuggestions = false }
        // Words offered from elsewhere in the chat (#1552): they land in the field, focused
        // and unsent, as on the Mac; after what is typed, never over it (#1665).
        // Only this chat's (#1679): another scene's are left for its own bar.
        .onChange(of: model.offeredPrompt) {
            guard let offered = model.offeredPrompt, offered.agentID == agent.id else { return }
            text = PromptQuote.givingBack(offered.words, to: text)
            attachments.append(contentsOf: offered.attachments)
            focused = true
            model.offeredPrompt = nil
        }
        // Quote in Prompt (#1553): added after what is typed, the caret after it.
        .onChange(of: model.offeredQuote) {
            guard let quote = model.offeredQuote, quote.agentID == agent.id else { return }
            text = PromptQuote.adding(quote.words, to: text)
            focused = true
            model.offeredQuote = nil
        }
        // A phone put in a pocket mid-sentence loses nothing.
        .onChange(of: scenePhase) { if scenePhase != .active { StartDraftKeeper.shared.flush() } }
        .onDisappear {
            dictation.stop()
            StartDraftKeeper.shared.flush()
        }
    }

    /// Everything, unless a question is up and the field is not being typed in.
    private var isShowingEverything: Bool { !isQuestionUp || focused }

    // MARK: What you want done

    /// Voice mode is on in this chat (#2375).
    private var voiceIsOn: Bool { VoiceMode.shared.isOn(in: agent.id) }

    private var field: some View {
        VStack(alignment: .leading, spacing: 8) {
            if !attachments.isEmpty {
                AttachmentStrip(attachments: $attachments,
                                capabilities: model.promptCapabilities(for: agent.runtimeID),
                                runtime: model.promptRuntimeName(for: agent.runtimeID))
            }
            // One visible line: Attach, the field and the actions on one row; two or more,
            // the actions under the words, in the same box, as on the Mac (#10126).
            PromptComposerLayout(hasLineBreak: !voiceIsOn && text.contains("\n"), spacing: Paper.Space.xs) {
                AttachButton(attachments: $attachments, refusal: $attachRefusal)
                input
                actions
            }
            // Each button is drawn small, at 32, and takes a 44 pt tap (#2897, #9233).
            .controlSize(.small)
        }
        .padding(Paper.Space.m)
        .paperRaised(in: RoundedRectangle(cornerRadius: Paper.Radius.floating))
    }

    /// The field, or voice mode's words in its place (#2322): the options stay under the box,
    /// to change one while it listens, as on the Mac (Alex, 2026-10-29).
    @ViewBuilder private var input: some View {
        if voiceIsOn {
            VoiceSpeechPrompt()
                .frame(minHeight: 44, alignment: .topLeading)
        } else {
            TextField(policyRefusal ?? PromptWords.placeholder(for: agent), text: $text, selection: $selection, axis: .vertical)
                .textFieldStyle(.plain)
                .appText(.reading)
                // One line to start, as on the Mac; it grows to 8, then scrolls (#10126).
                .lineLimit(1...8)
                .overlay(alignment: .topLeading) { HeardUnderline(dictation: dictation, text: text) }
                .focused($focused)
                .onChange(of: focused) { _, now in model.isTyping = now }
                // ⌘V of a picture from an iPad's keyboard attaches it (#396).
                .modifier(PastesPictures(attachments: $attachments, refusal: $attachRefusal))
                .accessibilityLabel("What to say to \(agent.title ?? "this agent")")
                // The Mac's keys, from an iPad's keyboard. SwiftUI hands these over from
                // a hardware keyboard only, so the on-screen one is left as iOS has it:
                // Return is a new line and Send is the button. From a hardware keyboard,
                // Return sends, and Shift-Return and Option-Return are a new line (#377, #1514).
                .onKeyPress(.return, phases: .down) { press in
                    guard PromptReturn(option: press.modifiers.contains(.option),
                                       shift: press.modifiers.contains(.shift)) == .send else { return .ignored }
                    if isCompleting || isMentioning { acceptSelected() } else { send() }
                    return .handled
                }
                .onKeyPress(.tab) {
                    if isCompleting || isMentioning {
                        acceptSelected()
                        return .handled
                    }
                    guard let suggestion else { return .ignored }
                    take(suggestion)
                    return .handled
                }
                .onKeyPress(.downArrow) {
                    if isCompleting {
                        selectedCommand = min(selectedCommand + 1, matchingCommands.count - 1)
                        return .handled
                    }
                    if isMentioning {
                        selectedMention = min(selectedMention + 1, mentions.count - 1)
                        return .handled
                    }
                    // The prompts sent before, as a terminal gives back its commands (#1551).
                    if let step = PromptHistory.recall(.down, text: text, sent: sentPrompts, at: recalled) {
                        text = step.text
                        recalled = step.at
                        return .handled
                    }
                    return .ignored
                }
                .onKeyPress(.upArrow) {
                    if isCompleting {
                        selectedCommand = max(selectedCommand - 1, 0)
                        return .handled
                    }
                    if isMentioning {
                        selectedMention = max(selectedMention - 1, 0)
                        return .handled
                    }
                    // The prompts sent before, as a terminal gives back its commands (#1551).
                    if let step = PromptHistory.recall(.up, text: text, sent: sentPrompts, at: recalled) {
                        text = step.text
                        recalled = step.at
                        return .handled
                    }
                    return .ignored
                }
                .onKeyPress(.escape) {
                    if isCompleting {
                        dismissedCommandTerm = commandQuery?.term
                        return .handled
                    }
                    if isMentioning {
                        dismissedMentionTerm = mentionQuery?.term
                        return .handled
                    }
                    guard suggestion != nil else { return .ignored }
                    dismissedSuggestions = true
                    return .handled
                }
        }
    }

    /// Dictate, Voice mode and one action at the right of the box (#10126).
    private var actions: some View {
    HStack(spacing: Paper.Space.xs) {
            DictateButton(dictation: dictation, begin: beginDictation, send: send)
            VoiceModeButton(agentID: agent.id, vocabulary: { speechSeeds }) { words, stopping in
                if let stopping { await model.stop(stopping) }
                return await model.send(words, to: agent.id, voice: true) ? agent.id : nil
            }

            // Voice mode's Stop is where send and stop are, as on the Mac (Alex, 2026-10-29).
            // While it works and nothing is typed, send is stop. Type and it is send
            // again, queueing what is typed for when the turn ends.
            if voiceIsOn {
                VoiceStopButton()
            } else if model.canStop(agent), !model.isStale(agent), text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
               sending == 0 {
                let acting = model.acting(agent.id)
                Button {
                    Task { await model.stop(agent.id) }
                } label: {
                    Group {
                        if acting == .stop {
                            ProgressView()
                        } else {
                            Image(icon: PromptWords.stopSymbol)
                                .appText(.reading).fontWeight(.semibold)
                        }
                    }
                    .frame(width: 22, height: 22)
                }
                .buttonStyle(.paper)
                .buttonBorderShape(.circle)
                // Held while something else is on its way to this agent. Not while it is Stop: (#87).
                // the one that went stays bright, as on the answer cards (#86), and the
                // model refuses a second press.
                .disabled(acting != nil && acting != .stop)
                .help(PromptWords.stopHelp)
                .accessibilityLabel("Stop")
                .accessibilityValue(acting == .stop ? Telling.words(doing: "Stopping", host: model.answerRecipient(agent.id)) : "")
            } else {
                // No spinner: the prompt is in the chat at once, as the person's bubble (#4814).
                Button(action: send) {
                    // Queue has its own icon, as on the Mac (#10122).
                    Image(icon: willQueue ? PromptWords.queueSymbol : PromptWords.sendSymbol(willQueue: false))
                        .appText(.reading).fontWeight(.semibold)
                        .frame(width: 22, height: 22)
                }
                .buttonStyle(.paperProminent)
                .buttonBorderShape(.circle)
                // Bright while a send is on its way, as the answer that went stays bright
                // on the cards (#86); `send()` refuses an empty field.
                .disabled(!canSend && sending == 0)
                .accessibilityLabel(PromptWords.sendLabel(willQueue: willQueue))
                // No line above the field (#5856): VoiceOver still hears that it is on its way.
                .accessibilityValue(sending > 0 ? Telling.words(doing: "Sending", host: model.answerRecipient(agent.id)) : "")
                .accessibilityHint(willQueue ? PromptWords.sendHelp(willQueue: true) : "")
            }
    }
    }

    /// Why nothing can be sent on the Mac's host now, in its organisation's words (#998). A
    /// server says its own when it refuses.
    private var policyRefusal: String? {
        agent.host == .mac ? model.policyState?.composerReason : nil
    }

    private var canSend: Bool {
        guard policyRefusal == nil else { return false }
        // A stopped workspace that starts when used keeps what is sent until it is up (#691 US3).
        return (!model.isStale(agent) || model.startsWhenUsed(agent.host)) && !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    /// Whether what is typed now will wait for the turn to end rather than go.
    private var willQueue: Bool { PromptWords.willQueue(agent, in: model.work) }

    private func send() {
        guard canSend else { return }
        dictation.stop()
        let outgoing = text
        let going = attachments
        text = ""
        attachments = []
        attachRefusal = nil
        draftLostSomething = false
        // Whatever was suggested has been answered, by being taken or by being typed
        // past. An emptied field must not offer last turn's words back.
        dismissedSuggestions = true
        // The keyboard goes (#2091): the reply is what comes next, and an open keyboard
        // hides half of it. A tap on the field brings it back.
        focused = false
        // What you just sent is the thing you want to see, so the conversation comes
        // back to its end even if you were reading three screens up.
        if let popped { popped.scrollToEnd() } else { model.scrollToEnd() }
        let agentID = agent.id
        Task {
            sending += 1
            let went = await model.send(outgoing, attachments: going, to: agentID)
            sending -= 1
            guard !went, model.chatID(popped) == agentID else { return }
            if model.work.holdsNotSent(outgoing, to: agentID) {
                // The failure adds controls after the keyboard closes. Bring them into view.
                if text.isEmpty, !focused {
                    if let popped { popped.scrollToEnd() } else { model.scrollToEnd() }
                }
            } else {
                text = PromptQuote.givingBack(outgoing, to: text)
                attachments.append(contentsOf: going)
            }
        }
    }

    // MARK: Said instead of typed

    /// The open folders, and this folder's titles and issue numbers (#2515). Read only when
    /// dictation or voice mode starts, never in `body` (#2732).
    private var speechSeeds: [String] {
        DictationVocabulary.seeds(folders: model.work.folders, agents: model.work.agents, in: agent.folderPath)
    }

    private func beginDictation() {
        focused = true
        // What is already in the field stays, and the words go in at the cursor.
        dictation.start(in: text, selection: DictationCursor.range(of: selection, in: text),
                        vocabulary: speechSeeds) { field, cursor in
            text = field
            selection = DictationCursor.selection(cursor, in: field)
        }
    }

    // MARK: Kept against this conversation

    private var draftKey: DraftKey { .agent(agent.id) }

    /// This conversation's own, files and all. Words typed for one agent never reach
    /// the next: the bar only ever holds what belongs to where it is.
    private func restoreDraft() {
        let draft = StartDraftKeeper.shared.draft(for: draftKey)
        text = draft?.text ?? ""
        attachments = draft?.attachments ?? []
        draftLostSomething = draft?.droppedInlineData ?? false
        dismissedSuggestions = false
    }

    private func keepDraft() {
        if text.isEmpty, attachments.isEmpty {
            StartDraftKeeper.shared.clear(draftKey)
        } else {
            StartDraftKeeper.shared.note(text, attachments, for: draftKey)
        }
    }

    // MARK: The runtime's commands

    /// This runtime's, and this agent's — the Claude adapter advertises the skills that
    /// happen to be installed, and Copilot thirty-odd of its own. Never a list of ours.
    private var commandQuery: SlashQuery? { SlashCommand.query(in: text) }

    private var matchingCommands: [SlashCommand] {
        guard let commandQuery else { return [] }
        return SlashCommand.matching(commandQuery.term, in: agent.availableCommands)
    }

    private var isCompleting: Bool {
        guard let commandQuery, !matchingCommands.isEmpty else { return false }
        return dismissedCommandTerm != commandQuery.term
    }

    private func accept(_ command: SlashCommand) {
        guard let commandQuery else { return }
        text = command.completing(commandQuery, in: text)
        selectedCommand = 0
        focused = true
    }

    private func acceptSelected() {
        if isMentioning, mentions.indices.contains(selectedMention) {
            accept(mentions[selectedMention])
            return
        }
        guard matchingCommands.indices.contains(selectedCommand) else { return }
        accept(matchingCommands[selectedCommand])
    }

    // MARK: Files named with an @, found on the Mac

    private var mentionQuery: MentionQuery? { FileMention.query(in: text) }

    private var isMentioning: Bool {
        guard let mentionQuery, !mentions.isEmpty else { return false }
        return dismissedMentionTerm != mentionQuery.term
    }

    /// The Mac walks its own disk for these; a phone asks the Mac to. What was typed
    /// since is the search that matters, so each keystroke cancels the last.
    private func updateMentions() {
        mentionSearch?.cancel()
        guard let mentionQuery, !mentionQuery.term.isEmpty else {
            mentions = []
            return
        }
        let term = mentionQuery.term
        let agentID = agent.id
        mentionSearch = Task {
            // A beat, so a word typed quickly is one question to the Mac, not six.
            try? await Task.sleep(for: .milliseconds(150))
            guard !Task.isCancelled else { return }
            let found = await model.mentions(term, for: agentID)
            guard !Task.isCancelled else { return }
            mentions = found
        }
    }

    /// The name goes in the words, and the file goes with them as the Mac's own path:
    /// the agent reads it on the Mac, so nothing is copied across the link.
    private func accept(_ mention: FileMention) {
        guard let mentionQuery else { return }
        text = mention.completing(mentionQuery, in: text)
        attachments.append(.file(mention.url))
        mentions = []
        selectedMention = 0
        focused = true
    }

    // MARK: What the agent thinks you might ask (031)

    /// Only while the field is empty: half a typed thought is already an answer to what
    /// was suggested. Only while no list is up.
    private var suggestion: SuggestedPrompt? {
        guard !dismissedSuggestions, text.isEmpty, !isCompleting, !isMentioning, !model.isStale(agent) else {
            return nil
        }
        return agent.suggestedPrompts.first
    }

    /// The words land in the field rather than going. The agent wrote them; sending
    /// them is still the person's move.
    private func take(_ suggestion: SuggestedPrompt) {
        text = suggestion.prompt
        focused = true
    }
}

/// The one thing the agent thinks you might ask next (031).
///
/// One chip, cut short at the width rather than scrolled: there is nothing beside it
/// to scroll to, and a scroller holding one thing reads as broken.
private struct SuggestionChip: View {
    let prompt: SuggestedPrompt
    let take: (SuggestedPrompt) -> Void

    var body: some View {
        Button { take(prompt) } label: {
            Text(prompt.label)
                .appText(.fine)
                .lineLimit(1)
                .truncationMode(.tail)
                .padding(.horizontal, Paper.Space.m)
                .padding(.vertical, Paper.Space.xs)
                .contentShape(.capsule)
                .paperPill()
                .paperHitArea()
        }
        .buttonStyle(.plain) // design-token-ignore button-style: The approved suggested prompt is a pill (#8582); the pill is drawn by paperPill.
        .padding(.horizontal, 2)
        .accessibilityHint("Puts this in the prompt. Nothing is sent yet.")
    }
}
