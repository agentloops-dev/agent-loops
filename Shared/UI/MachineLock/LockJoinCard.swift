import AgentsKitCore
import SwiftUI

/// Another of the person's clients asks to join their machine lock (#3490, D2): Compare
/// Digits sends this device's nonce, and once the other shows its own, both screens show six
/// digits; Approve signs its addClient. A machine that asks (#3491, D3) has the same card,
/// asked as "Approve the new machine …?", and Approve signs its addMachine. At the top of the
/// sidebar on the Mac and the Remote, beside the sign-in cards; the web page's is
/// `Web/src/views/LockJoins.tsx`.
struct LockJoinCard: View {
    let request: DaemonAPI.LockJoinRequest
    let step: LockState.Step
    /// Answered from here and not decided yet.
    let isAnswering: Bool
    let failure: String?
    let compare: () -> Void
    let approve: () -> Void
    let deny: () -> Void

    private var isMachine: Bool { request.machine != nil }

    private var title: String {
        isMachine ? LockWords.newMachine(request.name) : "\(request.name) \(LockWords.asks)"
    }

    var body: some View {
        // An Ask (#5031, #8611): Deny on the left, Compare Digits or Approve last.
        AskCard(icon: "lock.shield", title: title, size: .sidebar) {
            line.appText(.supporting)
            if let failure { FieldNote(text: failure) }
        } decline: {
            AskDecline("Deny", action: deny)
                .disabled(isAnswering)
        } buttons: {
            if isAnswering { ProgressView().controlSize(.small) }
            Group {
                switch step {
                case .waiting:
                    Button(LockWords.compare, action: compare)
                        .buttonStyle(.paperProminent)
                case .compare:
                    Button("Approve", action: approve)
                        .buttonStyle(.paperProminent)
                case .elsewhere, .revealing, .mismatch:
                    EmptyView()
                }
            }
            .disabled(isAnswering)
        }
        .reviewingFromRow("Review Digits…")
        .accessibilityLabel(title)
    }

    @ViewBuilder private var line: some View {
        switch step {
        case .waiting:
            Text(isMachine ? LockWords.compareMachine : LockWords.compareFirst).fixedSize(horizontal: false, vertical: true)
        case .elsewhere:
            Text(LockWords.elsewhere).fixedSize(horizontal: false, vertical: true)
        case .revealing:
            Text(LockWords.revealing(request.name)).fixedSize(horizontal: false, vertical: true)
        case .mismatch:
            Text(LockWords.mismatch(request.name)).fixedSize(horizontal: false, vertical: true)
        case .compare(let digits):
            // The digits in the code face, as the other screen (or the machine's log) shows them.
            let shown = Text(MachineLock.shown(digits)).monospaced().fontWeight(.semibold)
            Group {
                if isMachine {
                    Text("Approve only if the log of \(request.name) shows \(shown).")
                } else {
                    Text("Approve only if \(request.name) shows \(shown).")
                }
            }
            .fixedSize(horizontal: false, vertical: true)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(isMachine ? LockWords.approveMachineOnly(request.name, digits) : LockWords.approveOnly(request.name, digits))
        }
    }
}

/// This device is not in the person's lock yet (#3490): it waits for approval on another of
/// their devices, and shows the digits to compare once that device sent its nonce. With no
/// other device left, Use Recovery Key adds it with the key the person kept, and Start a New
/// Lock, with no key either, starts the lock again (#3493, D4).
struct ThisDeviceLockCard: View {
    let place: LockState.Place
    let isBusy: Bool
    let askAgain: () -> Void
    let useRecovery: (String) async -> String?
    let startNewLock: () -> Void
    @State private var recovering = false
    @State private var typed = ""
    @State private var failure: String?
    @State private var confirmsNewLock = false

    var body: some View {
        // An Ask with no foot (#8611): its buttons change with the step, under its words.
        AskCard(icon: "lock.shield", title: title, size: .sidebar) {
            switch place {
            case .asking(_, let digits?):
                Text("Check that the other device shows \(Text(MachineLock.shown(digits)).monospaced().fontWeight(.semibold)), then approve it there.")
                    .fixedSize(horizontal: false, vertical: true)
                    .accessibilityElement(children: .ignore)
                    .accessibilityLabel(LockWords.checkOther(digits))
                recovery
            case .asking:
                Text(LockWords.openOther).fixedSize(horizontal: false, vertical: true)
                recovery
            case .ended:
                HStack(spacing: Paper.Space.s) {
                    if !recovering {
                        Button(LockWords.useRecovery) { recovering = true }
                            .buttonStyle(.paper)
                    }
                    Button(LockWords.askAgain, action: askAgain)
                        .buttonStyle(.paper)
                }
                .cardButtons()
                if recovering { form }
            case .broken, .member, .unknown:
                EmptyView()
            }
        }
        .reviewingFromRow("Review Machine Lock…")
        .heldAlert(LockWords.newLockTitle, isPresented: $confirmsNewLock) {
            Button(LockWords.startNewLock, role: .destructive, action: startNewLock)
            Button("Cancel", role: .cancel) {}
        } message: {
            Text(LockWords.newLockMessage)
        }
    }

    @ViewBuilder private var recovery: some View {
        if recovering {
            form
        } else {
            Button(LockWords.useRecovery) { recovering = true }
                .buttonStyle(.paper)
                .cardButtons()
        }
    }

    /// The field for the recovery key, and its buttons.
    private var form: some View {
        VStack(alignment: .leading, spacing: Paper.Space.s) {
            TextField(LockWords.typeRecovery, text: $typed)
                .textFieldStyle(.roundedBorder)
                .monospaced()
                .autocorrectionDisabled()
                #if os(iOS)
                .textInputAutocapitalization(.characters)
                #endif
                .onSubmit(use)
            if let failure { FieldNote(text: failure) }
            // The Ask's order (#8611): the ways out on the left as links, Use last.
            HStack(spacing: 10) {
                HStack(spacing: Paper.Space.xs) {
                    AskDecline("Cancel") {
                        recovering = false
                        failure = nil
                    }
                    AskDecline(LockWords.startNewLock) { confirmsNewLock = true }
                }
                .appText(.fine)
                Spacer(minLength: Paper.Space.s)
                if isBusy { ProgressView().controlSize(.small) }
                Button(LockWords.use, action: use)
                    .buttonStyle(.paperProminent)
                    .disabled(typed.trimmingCharacters(in: .whitespaces).isEmpty)
            }
            .cardButtons()
            .disabled(isBusy)
        }
    }

    private func use() {
        let text = typed
        Task { failure = await useRecovery(text) }
    }

    private var title: String {
        switch place {
        case .ended(let denied): denied ? LockWords.denied : LockWords.expired
        case .broken(let failure): failure.isFork ? LockWords.forked : LockWords.broken(failure.why)
        default: LockWords.thisDevice
        }
    }
}

/// The recovery key on a device in the lock (#3493, D4): shown once after it is made, to keep
/// in a password manager; or an offer to make one while this is the lock's only client and it has
/// a machine other than this Mac's own host (#4248). The web
/// page's is `RecoveryKeyCard` in `Web/src/views/LockJoins.tsx`.
struct RecoveryKeyCard: View {
    let card: LockState.RecoveryCard
    let isBusy: Bool
    let make: () -> Void
    let dismiss: () -> Void
    @State private var copied = false

    var body: some View {
        switch card {
        case .none:
            EmptyView()
        case .offer:
            // An Ask (#8611): Skip on the left, Make last.
            AskCard(icon: "lock.shield", title: LockWords.makeRecovery, size: .sidebar) {
                Text(LockWords.recoveryWhy)
                    .appText(.supporting)
                    .fixedSize(horizontal: false, vertical: true)
            } decline: {
                AskDecline(LockWords.skip, action: dismiss)
                    .disabled(isBusy)
            } buttons: {
                if isBusy { ProgressView().controlSize(.small) }
                Button(LockWords.makeRecoveryButton, action: make)
                    .buttonStyle(.paperProminent)
                    .disabled(isBusy)
            }
        case .show(let text):
            // An Ask (#8611): Skip on the left, Copy, then Saved It last.
            AskCard(icon: "lock.shield", title: LockWords.saveRecovery, size: .sidebar) {
                Text(text)
                    .monospaced()
                    .fontWeight(.semibold)
                    .textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
                Text(LockWords.recoveryShownOnce)
                    .appText(.supporting)
                    .fixedSize(horizontal: false, vertical: true)
            } decline: {
                AskDecline(LockWords.skip, action: dismiss)
            } buttons: {
                Button(copied ? "Copied" : "Copy") {
                    Clipboard.copy(text)
                    copied = true
                }
                .buttonStyle(.paper)
                Button(LockWords.savedIt, action: dismiss)
                    .buttonStyle(.paperProminent)
            }
        }
    }
}

extension LockState {
    /// Whether this device shows its own card: asking, ended or broken.
    var showsThisDevice: Bool {
        switch place {
        case .asking, .ended, .broken: true
        case .member, .unknown: false
        }
    }
}
