import Foundation
import Testing
@testable import AgentsKitCore

/// The Remote's Settings in the Mac's groups (#9235): the control plane's row, reached or
/// failed; the Policy row's lock; only the machines of the project in view.
struct RemoteSettingsWordsTests {
    private var calendar: Calendar {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = TimeZone(identifier: "UTC") ?? .gmt
        return calendar
    }

    private let locale = Locale(identifier: "en_GB")
    private let read = Date(timeIntervalSince1970: 1_765_361_520) // 2025-12-10 10:12 UTC

    private func row(_ reach: ControlPlaneReach, connected: Bool, needsPairing: Bool = false,
                     read: Date?) -> RemoteSettingsWords.ControlPlaneRow {
        RemoteSettingsWords.controlPlane(reach: reach, connected: connected, needsPairing: needsPairing, read: read,
                                         now: self.read.addingTimeInterval(300), calendar: calendar, locale: locale)
    }

    @Test func aReachedControlPlaneSaysWhen() {
        let shown = row(ControlPlaneReach(onHomeMac: false, address: "control.agentloops.dev"), connected: true, read: read)
        #expect(shown.title == "control.agentloops.dev")
        #expect(shown.help == "Reached 10:12")
        #expect(shown.failure == nil)
    }

    @Test func onTheHomeMacTheRowIsTheMacsName() {
        let shown = row(ControlPlaneReach(onHomeMac: true, homeName: "studio-mini"), connected: true, read: nil)
        #expect(shown.title == "studio-mini")
        #expect(shown.help == "Connected")
    }

    @Test func aControlPlaneThatDoesNotAnswerIsTheFailedState() {
        let away = row(ControlPlaneReach(onHomeMac: false, address: "control.agentloops.dev"), connected: false, read: read)
        #expect(away.failure == "The control plane does not answer.")
        #expect(away.help?.hasPrefix("Last update") == true)
        let mac = row(ControlPlaneReach(onHomeMac: true, homeName: "studio-mini"), connected: false, read: nil)
        #expect(mac.failure == "studio-mini does not answer.")
        #expect(mac.help == nil)
    }

    @Test func notPairedSaysWhatToDoAndIsNotAFailure() {
        let shown = row(ControlPlaneReach(), connected: false, needsPairing: true, read: nil)
        #expect(shown.title == "The Mac")
        #expect(shown.failure == nil)
        #expect(shown.help?.contains("Scan the code") == true)
    }

    @Test func policyIsLockedOnlyWhenALayerAboveSetsIt() {
        #expect(RemoteSettingsWords.policyLock(nil) == nil)
        #expect(RemoteSettingsWords.policyLock(DaemonAPI.PolicyState()) == nil)
        #expect(RemoteSettingsWords.policyLock(DaemonAPI.PolicyState(stopAll: true)) == "Set by your organisation")
        #expect(RemoteSettingsWords.policyLock(DaemonAPI.PolicyState(noPolicy: true)) == "Set by your organisation")
    }

    @Test func machinesAreOnlyTheProjectsEachOnceWithItsFolders() {
        let box = MachineRef(rawValue: "build-box-2")
        let other = MachineRef(rawValue: "other")
        func folder(_ path: String, _ host: MachineRef, _ project: String?) -> DaemonAPI.FolderSummary {
            var summary = DaemonAPI.FolderSummary(folder: Folder(folder: URL(filePath: path)), name: path, exists: true,
                                                  lastActivityAt: Date(), counts: [:])
            summary.host = host
            summary.project = project
            return summary
        }
        let folders = [folder("/a", .mac, "harbor"), folder("/b", box, "harbor"), folder("/c", .mac, "harbor"),
                       folder("/d", other, "tide")]
        let shown = RemoteSettingsWords.projectMachines(folders, project: .project("harbor"))
        #expect(shown == [.init(host: .mac, folders: 2), .init(host: box, folders: 1)])
        #expect(RemoteSettingsWords.projectMachines(folders, project: nil).isEmpty)
        #expect(RemoteSettingsWords.machineHelp(offline: false, folders: 1) == "1 folder in this project")
        #expect(RemoteSettingsWords.machineHelp(offline: false, folders: 2) == "2 folders in this project")
        #expect(RemoteSettingsWords.machineHelp(offline: true, folders: 2) == "Offline")
    }
}
