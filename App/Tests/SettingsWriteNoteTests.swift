import Testing
@testable import Agents

/// A failed write in Project or Folder Settings shows in the sheet (#9170), not only behind it.
@MainActor
@Suite("Settings write note")
struct SettingsWriteNoteTests {
    @Test("A failed write shows as the sheet's failed note")
    func failureShows() {
        let writes = SettingsWriteNote()
        #expect(writes.note == nil)
        writes.record("The folder's .agents is read-only.")
        #expect(writes.note == .failure("Not saved. The folder's .agents is read-only."))
    }

    @Test("The next saved write takes the note away")
    func savedClears() {
        let writes = SettingsWriteNote()
        writes.record("The machine cannot be reached.")
        writes.record(nil)
        #expect(writes.note == nil)
    }

    @Test("Another pane takes the note away")
    func paneClears() {
        let writes = SettingsWriteNote()
        writes.record("The machine cannot be reached.")
        writes.clear()
        #expect(writes.note == nil)
    }
}
