import Foundation
import Testing
@testable import AgentsKitCore

/// New Machine's tested image section, in states and words (#9620, gate 2 of #9622).
@Suite("Tested machine images, in words")
struct MachineImageWordsTests {
    private let now = Date(timeIntervalSince1970: 2_000_000_000)
    private var calendar: Calendar {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = TimeZone(identifier: "UTC")!
        return calendar
    }

    private func image(_ id: String, state: DaemonAPI.MachineImageState = .ready, eligible: Bool = true,
                       security: Int = 1, verified: Date? = nil) -> DaemonAPI.MachineImage {
        .init(id: id, provider: ProviderID(rawValue: "do"), region: "nyc3", os: "ubuntu-24-04-x64",
              securityRevision: security, eligible: eligible, state: state, generation: 1, createdAt: now,
              verifiedAt: verified)
    }

    private func build(_ stage: DaemonAPI.MachineImageBuild.Stage, at offset: TimeInterval = 0,
                       code: String? = nil) -> DaemonAPI.MachineImageBuild {
        .init(id: "b\(offset)", imageId: "i", generation: 1, stage: stage, startedAt: now.addingTimeInterval(offset),
              errorCode: code)
    }

    private func images(_ images: [DaemonAPI.MachineImage], builds: [DaemonAPI.MachineImageBuild] = [],
                        ready: String? = nil, floor: Int = 1, queued: Bool? = nil,
                        cooldown: Date? = nil) -> DaemonAPI.MachineImages {
        .init(images: images, builds: builds,
              policy: .init(version: 1, desiredFingerprint: "fp", minimumSecurityRevision: floor,
                            readyImageId: ready, cooldownUntil: cooldown, refreshQueued: queued))
    }

    @Test func anEligibleImageIsOfferedWithItsDay() {
        let choice = MachineImageChoice(images([image("old"), image("new")], ready: "new"))
        #expect(choice.image?.id == "new")
        #expect(!choice.refreshing)
        #expect(MachineImageWords.refreshTitle(choice) == "Refresh Image")
        let verified = image("v", verified: now.addingTimeInterval(-86_400))
        #expect(MachineImageWords.imageLine(verified, now: now, calendar: calendar) == "Ubuntu 24.04 x64 · verified yesterday")
    }

    @Test func noImageSelectsFreshAndOffersToCreateOne() {
        let choice = MachineImageChoice(images([image("f", state: .failed, eligible: false)]))
        #expect(choice.image == nil)
        #expect(MachineImageWords.refreshTitle(choice) == "Create a Tested Image")
    }

    @Test func aRunningBuildKeepsThePreviousImageAndSaysItsStage() {
        let choice = MachineImageChoice(images([image("a")], builds: [build(.done, at: -100), build(.verify)], ready: "a"))
        #expect(choice.image?.id == "a")
        #expect(choice.refreshing)
        #expect(MachineImageWords.refreshingLine(choice) == "Refreshing image · verifying…")
        let queued = MachineImageChoice(images([image("a")], ready: "a", queued: true))
        #expect(queued.refreshing)
        #expect(MachineImageWords.refreshingLine(queued, now: now) == "Refresh queued · starting…")
        let waiting = MachineImageChoice(images([image("a")], ready: "a", queued: true, cooldown: now.addingTimeInterval(60)))
        #expect(MachineImageWords.refreshingLine(waiting, now: now) == "Refresh queued · it starts after the cooldown.")
    }

    @Test func aFailedRefreshSaysItsCodeAndRetries() {
        let choice = MachineImageChoice(images([image("a")], builds: [build(.done, at: -100), build(.failed, code: "check_failed")]))
        #expect(choice.failureCode == "check_failed")
        #expect(MachineImageWords.refreshTitle(choice) == "Retry")
        #expect(MachineImageWords.failureLine("check_failed") == "Code: check_failed")
        // An older failure under a newer passing build is not shown.
        let later = MachineImageChoice(images([image("a")], builds: [build(.failed, at: -100, code: "x"), build(.done)]))
        #expect(later.failureCode == nil)
    }

    @Test func anImageUnderTheSecurityFloorIsNotOffered() {
        let choice = MachineImageChoice(images([image("old", eligible: false, security: 1)], floor: 2))
        #expect(choice.image == nil)
        #expect(choice.belowSecurityFloor)
    }

    @Test func theNamesAndAgesReadAsWords() {
        #expect(MachineImageWords.osName("ubuntu-24-04-x64") == "Ubuntu 24.04 x64")
        #expect(MachineImageWords.osName("debian-12-x64") == "Debian 12 x64")
        #expect(MachineImageWords.lastUpdate(now.addingTimeInterval(-10), now: now) == "Last update just now")
        #expect(MachineImageWords.lastUpdate(now.addingTimeInterval(-120), now: now) == "Last update 2 minutes ago")
        #expect(MachineImageWords.lastUpdate(now.addingTimeInterval(-3600), now: now) == "Last update 1 hour ago")
    }
}
