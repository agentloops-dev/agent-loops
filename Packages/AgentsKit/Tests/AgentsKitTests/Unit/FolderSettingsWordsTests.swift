import Foundation
import Testing
@testable import AgentsKitCore

/// Folder Settings on the approved design (#8754): the title, the Place row and the banners.
@Suite("Folder Settings words")
struct FolderSettingsWordsTests {
    @Test func theTitleNamesTheFolderFirst() {
        #expect(FolderSettingsWords.title(folder: "shop-api", pane: "General") == "shop-api · General")
    }

    @Test func placeSaysTheMachineAndWhetherItIsOnline() {
        #expect(FolderSettingsWords.placeHelp(machine: "build-01", offline: false) == "On build-01 · Online")
        #expect(FolderSettingsWords.placeHelp(machine: "build-02", offline: true) == "On build-02 · Offline")
    }

    @Test func offlineSaysWhenTheSettingsWereRead() {
        let now = Date(timeIntervalSince1970: 1_000_000)
        #expect(FolderSettingsWords.offlineLine(machine: "build-02") == "build-02 is offline")
        #expect(FolderSettingsWords.offlineDetail(folder: "shop-jobs", since: now.addingTimeInterval(-7200), now: now)
            == "The settings of shop-jobs show as last read, 2 h ago. Changes wait until it is back.")
        #expect(FolderSettingsWords.offlineDetail(folder: "shop-jobs", since: nil, now: now)
            == "The settings of shop-jobs show as last read. Changes wait until it is back.")
    }

    @Test func missingNamesThePathAndTheMachine() {
        #expect(FolderSettingsWords.missingDetail(path: "~/src/shop-old", machine: "This Mac")
            == "~/src/shop-old is not on This Mac any more.")
    }

    @Test func moveNamesTheFolder() {
        #expect(FolderSettingsWords.moveTitle("shop-api") == "Move shop-api to another project")
    }

    /// #9169: a move opens no window, so the note does not promise one; the dialogs that the
    /// project menu opens have no "…" in their titles.
    @Test func moveSaysOnlyWhatHappens() {
        #expect(!FolderSettingsWords.moveNote.contains("window"))
        #expect(FolderSettingsWords.moving == "Moving…")
        #expect(!ProjectWords.newProjectTitle.contains("…"))
        #expect(!ProjectWords.renameTitle.contains("…"))
    }

    /// #9177: the missing-folder banner archives the folder, so it says "Archive", as the
    /// Archive Folder button does; "Remove…" only takes a folder out of a project.
    @Test func theMissingBannerSaysArchive() {
        #expect(FolderSettingsWords.archive == "Archive…")
        #expect(FolderSettingsWords.archiveQuestion("shop-old") == "Archive shop-old?")
        #expect(FolderSettingsWords.archiveButton == "Archive Folder")
        #expect(!FolderSettingsWords.archiveMessage.contains("Remove"))
    }

    /// #9180: General's Archive row asks first, so it ends in "…", and says what it does
    /// while it runs; the question's button has no "…".
    @Test func theArchiveRowAsksFirst() {
        #expect(FolderSettingsWords.archiveRowButton == FolderSettingsWords.archiveButton + "…")
        #expect(FolderSettingsWords.archiving.hasSuffix("…"))
    }

    /// #9177: a project the control plane does not name says why, not "None".
    @Test func aProjectWithNoNameSaysWhy() {
        let value = { (project: String?, name: String?, reachable: Bool, listed: Set<String>?) in
            FolderSettingsWords.projectValue(project: project, name: name, reachable: reachable, listed: listed)
        }
        #expect(value(nil, nil, true, []) == "None")
        #expect(value("p1", "Shop", true, ["p1"]) == "Shop")
        #expect(value("p1", nil, true, ["p2"]) == "Not named on the control plane")
        #expect(value("p1", nil, false, nil) == "Cannot reach the control plane")
        #expect(value("p1", nil, true, nil) == "Reading…")
        #expect(FolderSettingsWords.nameNote(named: true, reachable: true) == nil)
        #expect(FolderSettingsWords.nameNote(named: false, reachable: true) == "Not named on the control plane")
        #expect(FolderSettingsWords.nameNote(named: false, reachable: false) == "Cannot reach the control plane")
    }
}
