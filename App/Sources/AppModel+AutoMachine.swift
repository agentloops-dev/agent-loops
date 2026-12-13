import AgentsKitCore
import Foundation

/// New Session's Auto machine (#5375, specs/5373-auto-machine): the control plane picks the
/// machine and makes the words; the window draws them and starts where it says.
extension AppModel {
    /// The draft's folder, as the sidebar keys it.
    var draftFolderKey: FolderKey? {
        draftCwd.map { FolderKey(host: draftHost, folder: $0) }
    }

    /// The project the draft is in, by the control plane's id; nil for a folder that names none.
    var draftProjectID: String? {
        guard let key = draftFolderKey,
              let project = liveFolders.first(where: { $0.key == key })?.project, !project.isEmpty else { return nil }
        return project
    }

    /// The runtime Auto's machine is picked for: the one Auto (runtime) would use, or the one named.
    var draftAutoMachineRuntime: String? {
        isAutoDraft ? draftAutoPreview?.runtimeID : draftRuntimeID
    }

    var draftAutoMachineOS: String? {
        if composingInBackground { return backgroundMachineOS }
        if let composingWindow, ownWindow(of: composingWindow) == nil { return nil }
        return draftMachineOS
    }

    /// Start waits for a matching Auto preview when the form specifies an OS.
    var draftAutoMachineBlocksStart: Bool {
        guard let os = draftAutoMachineOS else { return false }
        let pick = draftAutoMachinePick(for: draftProjectID)
        return !AutoMachine.usable(pick) || pick?.os != os
    }

    func draftAutoMachinePick(for project: String?) -> DaemonAPI.AutoMachinePick? {
        guard let preview = draftAutoMachine, preview.project == project,
              preview.runtime == draftAutoMachineRuntime, preview.os == draftAutoMachineOS else { return nil }
        return preview.pick
    }

    /// Whether two ids name one machine: this Mac is `mac` until the control plane lists it.
    func sameMachine(_ a: MachineRef, _ b: MachineRef) -> Bool {
        if a == b { return true }
        let mine: (MachineRef) -> Bool = { $0 == .mac || $0 == self.thisMacHostID }
        return mine(a) && mine(b)
    }

    /// What Auto would pick for `project` and `runtimeID`; nil when the control plane does
    /// not say (none, or one older than auto-machine/1).
    func previewAutoMachine(project: String, runtimeID: String, os: String?) async -> DaemonAPI.AutoMachinePick? {
        guard let control = controlRequests else { return nil }
        return try? await control.call(DaemonAPI.Method.sessionsPreviewStart,
                                       DaemonAPI.AutoMachineRequest(project: project, runtimeID: runtimeID, os: os),
                                       returning: DaemonAPI.AutoMachinePick.self)
    }

    /// Asked again when the draft's project, machine or runtime moves.
    func refreshDraftAutoMachine() async {
        guard let project = draftProjectID, let runtime = draftAutoMachineRuntime else {
            draftAutoMachine = nil
            return
        }
        _ = await readDraftAutoMachine(project: project, runtime: runtime)
    }

    private func readDraftAutoMachine(project: String, runtime: String) async -> DaemonAPI.AutoMachinePick? {
        let os = draftAutoMachineOS
        let pick = await previewAutoMachine(project: project, runtimeID: runtime, os: os)
        guard !Task.isCancelled, project == draftProjectID, runtime == draftAutoMachineRuntime,
              os == draftAutoMachineOS else { return nil }
        draftAutoMachine = pick.map { (project, runtime, os, $0) }
        return pick
    }

    /// Ask again at Start, as the pick can change after the preview.
    func draftAutoMachineTarget() async -> AutoMachine.Target? {
        guard let key = draftFolderKey, let project = draftProjectID,
              let runtime = draftAutoMachineRuntime,
              let choice = NewSessionProject.choice(of: key, in: newSessionProjects) else { return nil }
        let named = composingInBackground ? backgroundNamedMachine : draftNamedMachine
        guard named != key, AutoMachine.usable(draftAutoMachinePick(for: project)) else { return nil }
        let os = draftAutoMachineOS
        let pick = await readDraftAutoMachine(project: project, runtime: runtime)
        if let os, pick?.os != os { return nil }
        return AutoMachine.target(from: key, project: choice.folders, pick: pick, same: sameMachine)
    }
}
