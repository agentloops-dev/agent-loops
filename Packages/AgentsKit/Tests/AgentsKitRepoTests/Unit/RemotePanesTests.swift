import Foundation
import Testing

/// The Remote has no test target. These checks pin the phone sheet's approved entry points
/// and pane order. The simulator walk checks what those entry points present.
@Suite("Remote iPhone panes")
struct RemotePanesTests {
    @Test func tabsAndMoreKeepTheirApprovedOrder() throws {
        let panes = try source("Remote/Sources/Panes/PaneState.swift")
        #expect(panes.contains("phonePrimary: [Pane] = [.tasks, .changes, .files, .terminal]"))
        #expect(panes.contains("phoneMore: [Pane] = [.page, .exchanged, .background, .simulator]"))
    }

    @Test func chatOpensTasksFromTheToolbarAndCount() throws {
        let chat = try source("Remote/Sources/Chat/RemoteChatView.swift")
        #expect(chat.contains("if PaneView.usesPhoneSheet { state.show(.tasks) }"))
        #expect(chat.contains("openTasks: openTasks"))
        #expect(chat.contains("return { model.panes.state(for: id).show(.tasks) }"))
        #expect(!chat.contains("edgePull"))

        let card = try source("Shared/UI/Chat/NowCard.swift")
        #expect(card.contains("taskButton(count, open: openTasks)"))
        #expect(card.contains("openTasks: actions.openTasks"))
    }

    @Test func phoneUsesTheMediumSheetWithAnAccessiblePanePicker() throws {
        let panes = try source("Remote/Sources/Panes/PaneHost.swift")
        #expect(panes.contains("chat.sheet(isPresented: isOpen)"))
        #expect(panes.contains(".paperSheet(.question)"))
        #expect(panes.contains("if dynamicTypeSize.isAccessibilitySize"))
        #expect(panes.contains("paneChoices(phonePrimary + phoneMore)"))
    }

    private func source(_ path: String) throws -> String {
        try String(contentsOf: DesignTokensTests.root.appending(path: path), encoding: .utf8)
    }
}
