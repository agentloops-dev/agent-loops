import SwiftUI

/// Why the last write in Project or Folder Settings failed (#9170). The switches and pickers
/// write at once and go back to the old value when the write fails; the sheet shows this as
/// its failed note above the foot (#8755), not behind the sheet in the window's problem.
@MainActor @Observable
final class SettingsWriteNote {
    /// Why the last write failed; nil when it was saved.
    private(set) var failure: String?

    /// The sheet's note: the failure, or nothing.
    var note: PaperSheetNote? { .failure(ifAny: failure.map(SettingsWriteWords.notSaved)) }

    /// What a write said: nil (saved) takes the note away, a reason shows it.
    func record(_ why: String?) { failure = why }

    /// A new pane: the last pane's failure is not about it.
    func clear() { failure = nil }
}

enum SettingsWriteWords {
    static func notSaved(_ why: String) -> String { "Not saved. \(why)" }
}

extension EnvironmentValues {
    /// The open settings sheet's note for a failed write (#9170); nil outside one.
    @Entry var settingsWriteNote: SettingsWriteNote?
}

extension AppModel {
    /// What a settings write said, into the sheet's note when there is one, else the
    /// window's problem.
    func settingsWrite(_ why: String?, into note: SettingsWriteNote?) {
        if let note {
            note.record(why)
        } else if let why {
            problem = why
        }
    }
}

