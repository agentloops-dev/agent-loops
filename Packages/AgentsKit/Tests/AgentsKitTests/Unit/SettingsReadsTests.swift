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

    /// A `control/*` notice reads only the part it names (finding 24 of #8750).
    @Test func aNoticeReadsOnlyThePartItNames() {
        typealias Note = DaemonAPI.Notification
        #expect(SettingsReads.controlParts(for: Note.controlHostChanged) == [.hosts])
        #expect(SettingsReads.controlParts(for: Note.controlClientChanged) == [.clients])
        #expect(SettingsReads.controlParts(for: Note.controlProvidersChanged) == [.providers])
        #expect(SettingsReads.controlParts(for: Note.controlGroupsChanged) == [.groups])
        #expect(SettingsReads.controlParts(for: Note.controlThisMacHostChanged) == [.status, .hosts])
        #expect(SettingsReads.controlParts(for: "control/webChanged") == [.status])
        // What the page does not show reads nothing (#2055).
        for quiet in [Note.controlJoinRequested, Note.controlUserSettingsChanged, Note.controlKeptChanged,
                      Note.controlProjectsChanged, Note.controlCapacityChanged] {
            #expect(SettingsReads.controlParts(for: quiet).isEmpty)
        }
        // A notice it does not know reads every part, as before.
        #expect(SettingsReads.controlParts(for: "control/somethingNew") == Set(SettingsReads.ControlPart.allCases))
    }
}

