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
}
