import AgentsKitCore
import Testing

struct MaturityTests {
    private let list = [
        EarlyFeature(capability: "chat.branch/1", level: .beta, title: "Branches", issue: 1, clients: nil),
        EarlyFeature(capability: "work.cache/1", level: .pilot, title: "Work cache", issue: 2, clients: [.mac]),
    ]

    @Test func aCapabilityThatIsNotListedIsGAAndShowsNoBadge() {
        #expect(EarlyFeatures.level(of: "host.wire/1", in: list) == .ga)
        #expect(EarlyFeatures.level(of: "chat.branch/1", in: list) == .beta)
        #expect(Maturity.ga.badge == nil && Maturity.ga.help == nil)
        for level in [Maturity.pilot, .alpha, .beta] {
            #expect(level.badge != nil)
            #expect(level.help?.hasPrefix((level.badge ?? "-") + ": ") == true, "the help line starts with its badge")
        }
        #expect(Maturity.pilot < .alpha && .alpha < .beta && .beta < .ga)
    }

    @Test func aPilotShowsOnlyOnItsClients() {
        #expect(EarlyFeatures.shows("work.cache/1", on: .mac, list: list))
        #expect(!EarlyFeatures.shows("work.cache/1", on: .web, list: list))
        #expect(EarlyFeatures.shows("host.wire/1", on: .web, list: list), "GA shows everywhere")
    }

    @Test func aClientOlderThanItsHostShowsTheHostsLevel() {
        // A host that says none is older than #6579: this client's own list.
        #expect(EarlyFeatures.level(of: "chat.branch/1", said: nil, in: list) == .beta)
        // One that says its levels: not named is GA there, named is its level.
        #expect(EarlyFeatures.level(of: "chat.branch/1", said: [:], in: list) == .ga)
        #expect(EarlyFeatures.level(of: "host.wire/1", said: ["host.wire/1": "alpha"], in: list) == .alpha)
        // A level this client does not know: its own list.
        #expect(EarlyFeatures.level(of: "chat.branch/1", said: ["chat.branch/1": "later"], in: list) == .beta)
    }

    @Test func whereNoOnePartRunsItTheLowestLevelShows() {
        let parts: [[String: String]?] = [[:], ["chat.branch/1": "alpha"], nil]
        #expect(EarlyFeatures.lowest(of: "chat.branch/1", said: parts, in: list) == .alpha)
        #expect(EarlyFeatures.lowest(of: "chat.branch/1", said: [], in: list) == .beta, "no part: its own list")
    }
}
