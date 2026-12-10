import Foundation
import Testing
@testable import AgentsKitCore

/// Settings reads the control plane again only when it needs to (#9172).
@Suite("Settings reads")
struct SettingsReadsTests {
    private let now = Date(timeIntervalSince1970: 2_000_000)

    @Test func providersRefreshWaitsThirtySeconds() {
        #expect(SettingsReads.providersRefreshDue(last: nil, now: now))
        #expect(!SettingsReads.providersRefreshDue(last: now.addingTimeInterval(-10), now: now))
        #expect(!SettingsReads.providersRefreshDue(last: now.addingTimeInterval(-29.9), now: now))
        #expect(SettingsReads.providersRefreshDue(last: now.addingTimeInterval(-30), now: now))
        // A clock that went back does not hold the refresh off.
        #expect(SettingsReads.providersRefreshDue(last: now.addingTimeInterval(60), now: now))
    }

    private func pool(_ projects: [String]?) -> DaemonAPI.WarmPool {
        .init(id: "p", name: "dev", provider: ProviderID(rawValue: "do"), size: nil, region: nil, runtimes: nil,
              projects: projects, minReady: 1, maxSize: 2, state: .keeping, ready: 0, settingUp: 0, claims: nil)
    }

    @Test func projectsAreReadOnlyForAnUnknownID() {
        #expect(!SettingsReads.poolProjectNamesNeeded([], known: [:]))
        #expect(!SettingsReads.poolProjectNamesNeeded([pool(nil), pool([])], known: [:]))
        #expect(SettingsReads.poolProjectNamesNeeded([pool(["a"])], known: [:]))
        #expect(!SettingsReads.poolProjectNamesNeeded([pool(["a"])], known: ["a": "Agents"]))
        #expect(SettingsReads.poolProjectNamesNeeded([pool(["a"]), pool(["b"])], known: ["a": "Agents"]))
    }
}
