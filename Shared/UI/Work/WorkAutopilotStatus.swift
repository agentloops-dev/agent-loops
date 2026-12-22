import AgentsKitCore

/// Autopilot status and the folder to which its controls write.
struct WorkAutopilotHeld: Equatable {
    var status: DaemonAPI.AutopilotStatus
    var folder: WorkNext.Folder

    static func ask(_ model: any WorkModel, _ folders: [WorkNext.Folder], keeping last: WorkAutopilotHeld? = nil) async
        -> WorkAutopilotHeld? {
        var first: WorkAutopilotHeld?
        for folder in folders {
            do {
                let status = try await model.forge(DaemonAPI.Method.autopilotStatus,
                                                   DaemonAPI.AutopilotRequest(folder: folder.url),
                                                   returning: DaemonAPI.AutopilotStatus.self, on: folder.host)
                let held = WorkAutopilotHeld(status: status, folder: folder)
                if status.mode != .off { return held }
                if first == nil { first = held }
            } catch {
                continue
            }
        }
        return first ?? last.flatMap { folders.contains($0.folder) ? $0 : nil }
    }
}
