import Foundation
import Testing

/// The Remote has no test target. These checks pin the approved entry points and pane order.
/// The simulator walk checks what those entry points present.
@Suite("Remote session panes")
struct RemotePanesTests {
    @Test func tabsAndMoreKeepTheirApprovedOrder() throws {
        let panes = try source("Remote/Sources/Panes/PaneState.swift")
        #expect(panes.contains("phonePrimary: [Pane] = [.tasks, .changes, .files, .terminal]"))
        #expect(panes.contains("phoneMore: [Pane] = [.page, .exchanged, .background, .simulator]"))
    }

    @Test func chatOpensTasksFromTheToolbarAndCount() throws {
        let chat = try source("Remote/Sources/Chat/RemoteChatView.swift")
        #expect(chat.contains("if sizeClass == .compact { state.show(.tasks) }"))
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

    @Test func padTabsAndKeyboardShareTheApprovedOrder() throws {
        let panes = try source("Remote/Sources/Panes/PaneState.swift")
        #expect(panes.contains("padPanes: [Pane] = [.files, .changes, .terminal, .browser, .exchanged, .background, .simulator, .tasks]"))
        let host = try source("Remote/Sources/Panes/PaneHost.swift")
        #expect(host.contains("Pane.padPanes"))
        let menu = try source("Remote/Sources/Tabs/RemotePadCommands.swift")
        #expect(menu.contains("Pane.padPanes.enumerated()"))
    }

    @Test func padTasksUseTheSharedBadgeAndRecordOnlyTheVisiblePlan() throws {
        let host = try source("Remote/Sources/Panes/PaneHost.swift")
        #expect(host.contains("agent.tasksBadge(seen: state.seenPlan)"))
        #expect(host.contains("if showsTasks { state.seenPlan = agent.planInForce }"))
        #expect(host.contains("state.pane == .tasks && scenePhase != .background"))
        #expect(host.contains("ChatLines.planDone(plan)"))
        #expect(host.contains("ContentUnavailableView(\"No plan\""))
    }

    private func source(_ path: String) throws -> String {
        try String(contentsOf: DesignTokensTests.root.appending(path: path), encoding: .utf8)
    }
}
