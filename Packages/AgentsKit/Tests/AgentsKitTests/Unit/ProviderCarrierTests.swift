@testable import AgentsKitCore
import Foundation
import Testing

/// The machine that carries a provider (#3496), as the web page's `machineProviders.ts` says it.
@Suite("Provider carrier")
struct ProviderCarrierTests {
    private func host(_ id: String, _ name: String, state: String = "online", owner: String? = "alex",
                      capabilities: [String]? = [Capability.providersCarry1]) -> DaemonAPI.ControlMachine {
        var h = DaemonAPI.ControlMachine(id: MachineRef(rawValue: id), name: name, platform: "macOS", version: "0.17",
                                         state: state, reach: "direct", machineID: nil)
        h.owner = owner
        h.capabilities = capabilities
        return h
    }

    @Test func choicesAreThePersonsOnlineMachinesThatCanTheirOwnFirst() {
        let hosts = [host("b", "box"), host("m", "mac"), host("a", "attic"), host("o", "off", state: "offline"),
                     host("s", "sam's", owner: "sam"), host("x", "old", capabilities: [])]
        #expect(ProviderCarrier.choices(hosts, person: "alex", own: MachineRef(rawValue: "m")).map(\.name)
            == ["mac", "attic", "box"])
        #expect(ProviderCarrier.choices(hosts, person: "alex", own: nil).map(\.name) == ["attic", "box", "mac"])
    }

    @Test func editStartsAtTheOneItHasAndMovingAsksForSecrets() {
        let hosts = [host("a", "attic"), host("b", "box")]
        let provider = DaemonAPI.ProviderSummary(id: ProviderID(rawValue: "do"), name: "DO", kind: "commands",
                                                 preset: "digitalocean-api", machine: MachineRef(rawValue: "b"),
                                                 machineName: "box")
        #expect(ProviderCarrier.start(provider, choices: hosts) == MachineRef(rawValue: "b"))
        #expect(ProviderCarrier.start(nil, choices: hosts) == MachineRef(rawValue: "a"))
        #expect(!ProviderCarrier.moves(provider, to: MachineRef(rawValue: "b")))
        #expect(ProviderCarrier.moves(provider, to: MachineRef(rawValue: "a")))
    }

    @Test func theCardSaysWhichMachineAndWhenItIsOffline() {
        var provider = DaemonAPI.ProviderSummary(id: ProviderID(rawValue: "do"), name: "DO", kind: "commands",
                                                 machine: MachineRef(rawValue: "b"), machineName: "box")
        #expect(ProviderCarrier.carriedBy(provider) == "Carried by box")
        #expect(ProviderCarrier.offline(provider) == nil)
        provider.machineOffline = true
        #expect(ProviderCarrier.offline(provider) == "box is offline: its machines can’t be started or stopped until it is back.")
        provider.machine = nil
        #expect(ProviderCarrier.carriedBy(provider) == nil)
        #expect(ProviderCarrier.secretsFoot("box") == "Tokens and keys go to box, which keeps them. The control plane keeps none.")
    }

    /// #10587: a Coder card with an offline carrier said it three times (its note, the list
    /// failure and the carrier line). It says it once, in the Coder note.
    @Test func anOfflineCarrierIsSaidOnce() {
        let coder = DaemonAPI.ProviderCoder(deployment: "https://coder.acme.dev", userId: "u1", username: "alex",
                                            method: "token", state: "connected")
        var provider = DaemonAPI.ProviderSummary(id: ProviderID(rawValue: "c"), name: "Coder", kind: "commands",
                                                 preset: CoderSetupWords.preset, current: false,
                                                 problem: "box, which carries it, is offline.",
                                                 machine: MachineRef(rawValue: "b"), machineName: "box")
        provider.machineOffline = true
        let note = CoderSetupWords.note(coder, machine: "box", machineOffline: true)
        #expect(note == "box keeps the Coder connection and is offline. Workspaces cannot start or stop until it is back.")
        let noted = ProviderCarrier.cardLines(provider, noted: true)
        #expect(noted.problem == nil)
        #expect(noted.carrier == nil)

        // A card with no note says it once, in the carrier line.
        let plain = ProviderCarrier.cardLines(provider, noted: false)
        #expect(plain.problem == nil)
        #expect(plain.carrier == ProviderCarrier.offline(provider))

        // Online again: the failure and the carrier show as before.
        provider.machineOffline = false
        provider.problem = "boom"
        let online = ProviderCarrier.cardLines(provider, noted: false)
        #expect(online.problem == "Could not list: boom")
        #expect(online.carrier == "Carried by box")
        provider.machine = nil
        #expect(ProviderCarrier.cardLines(provider, noted: false).carrier == ProviderCarrier.notCarried)
    }

    /// #10585: Reconnect with its carrier offline said choose a machine but showed none. It
    /// asks which machine keeps the connection then, as Add does, and connects on the one chosen.
    @Test func reconnectAsksForAKeeperOnlyWhenItsCarrierIsOffline() {
        let online = [host("a", "attic"), host("b", "box")]
        let provider = DaemonAPI.ProviderSummary(id: ProviderID(rawValue: "c"), name: "Coder", kind: "commands",
                                                 preset: CoderSetupWords.preset, machine: MachineRef(rawValue: "b"),
                                                 machineName: "box")
        let chosen = MachineRef(rawValue: "a")
        #expect(ProviderCarrier.asksKeeper(nil, choices: online))
        #expect(ProviderCarrier.keeper(nil, chosen: chosen, choices: online) == chosen)
        // Its carrier online: Reconnect stays on it and asks nothing.
        #expect(!ProviderCarrier.asksKeeper(provider, choices: online))
        #expect(ProviderCarrier.keeper(provider, chosen: chosen, choices: online) == MachineRef(rawValue: "b"))
        // Offline: it asks, starts at an online one, and connects there.
        let offline = [host("a", "attic")]
        #expect(ProviderCarrier.asksKeeper(provider, choices: offline))
        let start = ProviderCarrier.start(provider, choices: offline)
        #expect(start == chosen)
        #expect(ProviderCarrier.keeper(provider, chosen: start, choices: offline) == chosen)
        // None online: nothing to connect on.
        #expect(ProviderCarrier.keeper(provider, chosen: ProviderCarrier.start(provider, choices: []), choices: []) == nil)
    }
}
