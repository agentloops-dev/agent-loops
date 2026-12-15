import AgentsKitCore
import Foundation

/// Step 7 of a machine's set-up (#5361, epic #5353, "Sign-in", board 2 note 4): each runtime that
/// is not signed in on a new machine signs in with the first supported way. It tries a key from
/// Secrets for runtimes that use a key. Grok uses its subscription account and skips key lookup.
/// When needed, the runtime's device-code sign-in appears in a card with the code and link. The
/// step waits for the person. A login is never copied from this Mac.
///
/// It runs while the machine's step 7 is running or waits for the person, from the window that
/// hears of the machine, so the keys are written whether or not the page is open. The sign-ins a
/// card waits on are cancelled on the machine when the step ends.
@MainActor
@Observable
final class MachineSignInDriver {
    /// One runtime that still needs a sign-in from this Mac.
    struct Card: Identifiable, Equatable {
        var id: String { runtimeID }
        let runtimeID: String
        let runtimeName: String
        /// The runtime's own sign-in, with its code and page.
        var step: DaemonAPI.RuntimeSignInStep?
        /// Why no key was used, or what the person does, in a line.
        var note: String?
        /// Why the last try failed.
        var problem: String?
        var busy = false
    }

    private(set) var cards: [MachineRef: [Card]] = [:]
    private(set) var listProblems: [MachineRef: String] = [:]
    private(set) var refreshing: Set<MachineRef> = []
    @ObservationIgnored private var loops: [MachineRef: Task<Void, Never>] = [:]
    @ObservationIgnored private var tried: [MachineRef: Set<String>] = [:]

    /// The runtimes that this client can sign in on a machine. Each supports runtimes/signInStart;
    /// only some also support runtimes/signInKey.
    static let clientSignIn: Set<String> = ["claude", "codex", "grok"]

    /// These runtimes use account sign-in in setup, not a key from Secrets.
    private static let accountSignInOnly: Set<String> = ["grok"]

    /// Called on each list of the control plane's machines: starts the loop for a machine that is at
    /// step 7.
    func follow(_ host: MachineRef, model: AppModel) {
        guard loops[host] == nil, Self.active(model.hosts.controlRows[host]?.setup) else { return }
        loops[host] = Task { [weak self, weak model] in
            guard let self, let model else { return }
            await self.run(host, model: model)
        }
    }

    /// Whether step 7 is on: running, or waiting for the person.
    static func active(_ setup: DaemonAPI.MachineSetup?) -> Bool {
        guard let step = setup?.steps.first(where: { $0.id == "signIn" }) else { return false }
        return step.state == .running || step.state == .needsYou
    }

    private func run(_ host: MachineRef, model: AppModel) async {
        defer {
            loops[host] = nil
            tried[host] = nil
            listProblems[host] = nil
        }
        while !Task.isCancelled, Self.active(model.hosts.controlRows[host]?.setup) {
            await refresh(host, model: model)
            try? await Task.sleep(for: .seconds(3))
        }
        // The step is over: a sign-in that nobody finished is stopped on the machine.
        for card in cards[host] ?? [] {
            if let step = card.step {
                _ = try? await model.client(for: host).call(
                    DaemonAPI.Method.runtimesSignInFinish, DaemonAPI.RuntimeSignInFinish(signInID: step.signInID, cancel: true),
                    returning: RuntimeStatus.self)
            }
        }
        cards[host] = nil
    }

    func refresh(_ host: MachineRef, model: AppModel) async {
        guard Self.active(model.hosts.controlRows[host]?.setup), !refreshing.contains(host) else { return }
        refreshing.insert(host)
        defer { refreshing.remove(host) }
        let result: Result<[RuntimeStatus], any Error>
        do {
            result = .success(try await model.client(for: host).call(
                DaemonAPI.Method.runtimesList, Optional<String>.none, returning: [RuntimeStatus].self))
        } catch {
            result = .failure(error)
        }
        guard !Task.isCancelled, Self.active(model.hosts.controlRows[host]?.setup) else { return }
        for status in acceptRuntimeList(result, on: host) {
            await attempt(status, on: host, model: model)
        }
    }

    /// A failed read cannot tell us that a runtime signed in or went away.
    func acceptRuntimeList(_ result: Result<[RuntimeStatus], any Error>, on host: MachineRef) -> [RuntimeStatus] {
        switch result {
        case .failure(let error):
            listProblems[host] = Self.words(error)
            return []
        case .success(let listed):
            listProblems[host] = nil
            let waiting = listed.filter(\.needsSignIn)
            let ids = Set(waiting.map(\.runtime.id))
            cards[host]?.removeAll { !ids.contains($0.runtimeID) }
            let previous = tried[host, default: []]
            tried[host] = ids
            return waiting.filter { !previous.contains($0.runtime.id) }
        }
    }

    /// Try an allowed key from Secrets, then start sign-in on the server.
    private func attempt(_ status: RuntimeStatus, on host: MachineRef, model: AppModel) async {
        let id = status.runtime.id, name = status.runtime.name
        var card = Card(runtimeID: id, runtimeName: name)
        let found: DaemonAPI.SecretSignInKey?
        if Self.accountSignInOnly.contains(id) {
            found = nil
            card.note = "Grok signs in with a Grok Build account. Machine setup does not use an API key."
        } else {
            found = try? await model.macClient.call(DaemonAPI.Method.secretsSignInKey,
                                                    DaemonAPI.SecretSignInKeyRequest(runtimeID: id),
                                                    returning: DaemonAPI.SecretSignInKey.self)
        }
        if let key = found?.value, let secret = found?.name {
            if Self.clientSignIn.contains(id) {
                do {
                    try await model.runtimeSignInKey(id, key: key, on: host)
                    return
                } catch {
                    card.note = "\(secret) from Secrets was not taken: \(Self.words(error))"
                }
            } else {
                card.note = "\(secret) is in Secrets, but \(name) cannot take it from here yet."
            }
        } else if let refused = found?.refused.first {
            card.note = "\(refused) has Ask before use, so it is not used here."
        } else if let looked = found?.looked.first {
            card.note = "No key in Secrets. Put \(looked) there to sign in without a code."
        }
        if Self.clientSignIn.contains(id) {
            do {
                card.step = try await model.runtimeSignInStart(id, on: host)
            } catch {
                card.problem = Self.words(error)
            }
        } else {
            card.problem = "\(name) signs in on the machine from a terminal."
        }
        cards[host, default: []].append(card)
    }

    /// Submits the pasted code, or checks the sign-in after the person types the device code.
    func finish(_ runtimeID: String, on host: MachineRef, code: String?, signInID: String, model: AppModel) async {
        guard let at = cards[host]?.firstIndex(where: { $0.runtimeID == runtimeID }),
              let card = cards[host]?[at], !card.busy, let step = card.step else { return }
        guard signInID == step.signInID else { return }
        if step.wantsCode {
            guard let code, !code.isEmpty else { return }
        }
        cards[host]?[at].busy = true
        cards[host]?[at].problem = nil
        do {
            try await model.runtimeSignInFinish(
                .init(signInID: step.signInID, code: step.wantsCode ? code : nil),
                on: host)
            cards[host]?.removeAll { $0.step?.signInID == step.signInID }
        } catch {
            guard let now = cards[host]?.firstIndex(where: { $0.step?.signInID == step.signInID }) else { return }
            cards[host]?[now].busy = false
            cards[host]?[now].problem = step.wantsCode ? RuntimeSignInWords.codeFailed : Self.words(error)
            if step.wantsCode {
                cards[host]?[now].step = nil
                try? await model.runtimeSignInFinish(.init(signInID: step.signInID, cancel: true), on: host)
            }
        }
    }

    /// Replaces an open or stopped sign-in.
    func restart(_ runtimeID: String, on host: MachineRef, model: AppModel) async {
        guard let at = cards[host]?.firstIndex(where: { $0.runtimeID == runtimeID }),
              let card = cards[host]?[at], !card.busy || card.step != nil else { return }
        cards[host]?[at].busy = true
        cards[host]?[at].step = nil
        cards[host]?[at].problem = nil
        if let previous = card.step {
            try? await model.runtimeSignInFinish(.init(signInID: previous.signInID, cancel: true), on: host)
        }
        guard Self.active(model.hosts.controlRows[host]?.setup) else { return }
        do {
            let step = try await model.runtimeSignInStart(runtimeID, on: host)
            guard let now = cards[host]?.firstIndex(where: { $0.runtimeID == runtimeID && $0.busy && $0.step == nil }) else {
                try? await model.runtimeSignInFinish(.init(signInID: step.signInID, cancel: true), on: host)
                return
            }
            cards[host]?[now].step = step
            cards[host]?[now].busy = false
        } catch {
            guard let now = cards[host]?.firstIndex(where: { $0.runtimeID == runtimeID && $0.busy && $0.step == nil }) else { return }
            cards[host]?[now].problem = Self.words(error)
            cards[host]?[now].busy = false
        }
    }

    private static func words(_ error: any Error) -> String {
        (error as? JSONRPCError)?.message ?? error.localizedDescription
    }
}
