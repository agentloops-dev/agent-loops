import SwiftUI
import Testing
@testable import Agents

/// The touch sizes of the shared rows, pills and buttons (#9233; `docs/reference/design-system.md`,
/// "Touch sizes"): the Remote reads `Paper.Metrics.touch`, the Mac `Paper.Metrics.pointer`.
@Suite("Paper metrics")
struct PaperMetricsTests {
    @Test("The touch sizes are the -touch tokens")
    func touchSizes() {
        let touch = Paper.Metrics.touch
        #expect(touch.rowHeight == 44)
        #expect(touch.rowHeightTwoLine == 60)
        #expect(touch.rowRadius == 10)
        #expect(touch.pillHeight == 28)
        #expect(touch.hit == 44)
        #expect(touch.buttonHeight(for: .regular) == 44)
        #expect(touch.buttonHeight(for: .small) == 32)
        #expect(touch.buttonHeight(for: .large) == 44)
        #expect(touch.iconButton(for: .regular) == 44)
        #expect(touch.iconButton(for: .small) == 32)
    }

    @Test("A small touch control keeps a 44 hit area round it")
    func smallControlsKeepTheHitArea() throws {
        let touch = Paper.Metrics.touch
        let hit = try #require(touch.hit)
        #expect(hit >= touch.buttonHeight(for: .small))
        #expect(hit >= touch.iconButton(for: .small))
        #expect(hit >= (touch.pillHeight ?? 0))
    }

    @Test("The Mac keeps its sizes")
    func pointerSizes() {
        let pointer = Paper.Metrics.pointer
        #expect(Paper.Metrics.current == pointer)
        #expect(pointer.rowHeight == 28)
        #expect(pointer.rowHeightTwoLine == 46)
        #expect(pointer.rowRadius == 6)
        #expect(pointer.pillHeight == nil)
        #expect(pointer.hit == nil)
        #expect(pointer.buttonHeight(for: .regular) == 24)
        #expect(pointer.buttonHeight(for: .small) == 20)
        #expect(pointer.buttonHeight(for: .large) == 28)
        #expect(pointer.iconButton(for: .regular) == 28)
        #expect(pointer.iconButton(for: .small) == 24)
    }
}
