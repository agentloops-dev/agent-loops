@testable import AgentsKitCore
import Foundation
import Testing

/// The message tones and toast times of docs/reference/design-system.md, "Messages" (#4737).
@Suite("Message tones")
struct MessageToneTests {
    @Test func eachToneHasItsOwnSymbol() {
        let symbols = MessageTone.allCases.map(\.symbol)
        #expect(Set(symbols).count == MessageTone.allCases.count)
        #expect(MessageTone.failure.symbol == "xmark.octagon.fill")
        #expect(MessageTone.warning.symbol == "exclamationmark.triangle.fill")
    }

    /// The approved banner's tones (#8585): failure, warning, needs you, info and success
    /// (busy is info with a spinner).
    @Test func theBannerHasFiveTones() {
        #expect(MessageTone.allCases == [.neutral, .attention, .warning, .failure, .success])
    }

    @Test func aWarningToastGoesAfterFourSeconds() {
        #expect(ToastTime.seconds(tone: .warning, undo: false) == 4)
        #expect(ToastTime.seconds(tone: .warning, undo: true) == 8)
    }

    @Test func aHelpTagSaysTheNameItsKeyAndWhyItIsOff() {
        #expect(HelpTag.text("Close") == "Close")
        #expect(HelpTag.text("Archive", key: "⌘⌫") == "Archive (⌘⌫)")
        #expect(HelpTag.text("Archive", key: " ", off: "") == "Archive")
        #expect(HelpTag.text("New Session", key: "⌘N", off: "Open a project first.")
            == "New Session (⌘N)\nOpen a project first.")
    }

    @Test func aSuccessGoesAfterFourSecondsAnUndoAfterEightAndAFailureStays() {
        #expect(ToastTime.seconds(tone: .success, undo: false) == 4)
        #expect(ToastTime.seconds(tone: .success, undo: true) == 8)
        #expect(ToastTime.seconds(tone: .neutral, undo: false) == 4)
        #expect(ToastTime.seconds(tone: .failure, undo: false) == nil)
        #expect(ToastTime.seconds(tone: .failure, undo: true) == nil)
    }

    @Test func archiveUndoIsOfferedForAnUndoToastsTime() {
        #expect(ArchiveUndo.seconds == ToastTime.undo)
    }
}
