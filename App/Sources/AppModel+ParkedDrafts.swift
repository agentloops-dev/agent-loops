import AgentsKitCore
import Foundation

/// A New Session form, parked under its folder while its window is at the back (#8888).
struct ParkedDraft {
    var runtimeID: String?
    var servers: [MCPServer]
    var draftID: UUID?
    var options: [ConfigOption]
    var commands: [SlashCommand]
    var chosen: [String: JSONValue]
    var autoPreview: AutoPreview?
    /// The host said more about the draft while it was parked: said again when it is taken.
    var late: DaemonAPI.DraftOptionsNotification?
    var worktrees: DaemonAPI.WorktreesListResponse
    var personas: [Persona]
    var persona: String?
    var personaAuto: Bool
    var autoPick: Persona.AutoPick?
    var pendingPersona: Persona?
    var host: MachineRef
}

/// One draft form for every window, and it follows the window in front (#1089). A switch
/// between project windows parks the form of the window that goes to the back, and takes
/// back the parked form of the one in front: no call to the host (#8888). Before, each
/// switch asked again for the options, worktrees and personas (about 4 calls).
extension AppModel {
    /// Point the draft at the folder of the window in front (`window` nil for the main
    /// window). `again`: the window came to the front, not a new folder in it.
    func adoptDraft(folder: URL?, window: FolderKey?, again: Bool) {
        let before = draftFolderKey
        let oldWindow = composingWindow
        if draftCwd != folder { draftMachineOS = nil }
        composingWindow = window
        // The draft is this window's again, not New Session in Background's (#5798).
        composingInBackground = false
        guard let folder, draftCwd != folder || (again && oldWindow != window) else { return }
        let key = FolderKey(host: draftHost, folder: folder)
        // The same folder on the same machine: the form is this window's already.
        if key == before, draftFormIsSettled { return }
        if let before, before != key { park(under: before) }
        if takeParked(key) { return }
        if draftCwd == folder, before?.host != draftHost { reloadDraftFolderChoices() }
        draftCwd = folder
        Task { await loadDraftOptions() }
    }

    /// Whether the form has every answer it asked for, so it can be parked and taken
    /// back as it is.
    private var draftFormIsSettled: Bool {
        guard !isLoadingDraftOptions, draftOptionsFailure == nil, draftWorktree == nil,
              draftWorktreesAnswered, draftPersonasAnswered, draftRuntimeID != nil else { return false }
        return isAutoDraft ? draftAutoPreview != nil : draftID != nil
    }

    /// Park the form under `key`, or let its draft go when it is not settled.
    private func park(under key: FolderKey) {
        guard draftFormIsSettled else { return }
        let form = ParkedDraft(runtimeID: draftRuntimeID, servers: draftServers, draftID: draftID,
                               options: draftOptions, commands: draftCommands, chosen: draftChosen,
                               autoPreview: draftAutoPreview, worktrees: draftWorktrees,
                               personas: draftPersonas, persona: draftPersona, personaAuto: draftPersonaAuto,
                               autoPick: draftAutoPick, pendingPersona: pendingPersona, host: key.host)
        letGo(parked: parkedDrafts.park(form, under: key))
        // Kept with the parked form: the form that comes next must not let it go.
        draftID = nil
    }

    /// Take back the form parked under `key`. False when there is none to take, or it is
    /// for another runtime or other servers.
    private func takeParked(_ key: FolderKey) -> Bool {
        let (taken, dropped) = parkedDrafts.take(key)
        letGo(parked: dropped)
        guard let form = taken else { return false }
        guard form.runtimeID == draftRuntimeID, form.servers == draftServers else {
            letGo(parked: [form])
            return false
        }
        // Answers still on the way are for the form that went to the back.
        draftOptionsGeneration += 1
        draftWorktreesGeneration += 1
        letGo(draft: draftID)
        restoringDraft = true
        draftCwd = key.folder
        restoringDraft = false
        draftWorktree = nil
        draftWorktrees = form.worktrees
        draftWorktreesAnswered = true
        draftPersonas = form.personas
        draftPersonasAnswered = true
        draftPersona = form.persona
        draftPersonaAuto = form.personaAuto
        draftAutoPick = form.autoPick
        pendingPersona = form.pendingPersona
        draftID = form.draftID
        draftOptions = form.options
        draftCommands = form.commands
        draftChosen = form.chosen
        putBackAutoPreview(form.autoPreview)
        draftOptionsFailure = nil
        isLoadingDraftOptions = false
        if let late = form.late { settleDraft(late) }
        return true
    }

    /// The host said more about a draft that is parked: kept for when it is taken back.
    /// True when the draft was a parked one.
    func noteParked(_ notification: DaemonAPI.DraftOptionsNotification) -> Bool {
        var found = false
        parkedDrafts.update(where: { $0.draftID == notification.draftID }) {
            $0.late = notification
            found = true
        }
        return found
    }

    private func letGo(parked forms: [ParkedDraft]) {
        for form in forms {
            guard let draft = form.draftID else { continue }
            let host = client(for: form.host)
            Task {
                _ = try? await host.call(DaemonAPI.Method.agentsDiscardDraft, DaemonAPI.DiscardDraftRequest(draftID: draft))
            }
        }
    }
}
