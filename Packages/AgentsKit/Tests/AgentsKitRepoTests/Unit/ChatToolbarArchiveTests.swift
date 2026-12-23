import Foundation
import Testing

/// The Mac app has no unit-test target. Its two chat toolbars, the main window's (and a project
/// window's) and a session's own window's, draw one shared Archive button (#9230), so they cannot
/// drift apart again.
@Suite("Chat toolbars' Archive button")
struct ChatToolbarArchiveTests {
    private static let root = URL(filePath: #filePath)
        .deletingLastPathComponent().deletingLastPathComponent()
        .deletingLastPathComponent().deletingLastPathComponent()
        .deletingLastPathComponent().deletingLastPathComponent()

    private func source(_ path: String) throws -> String {
        try String(contentsOf: Self.root.appending(path: path), encoding: .utf8)
    }

    @Test func bothChatToolbarsDrawTheSharedButton() throws {
        let main = try source("App/Sources/Folders/AllProjectsWindow.swift")
        let toolbar = try #require(main.range(of: "private var toolbar: some ToolbarContent"))
        #expect(main[toolbar.lowerBound...].contains("ArchiveButton(agent: agent)"))

        let popped = try source("App/Sources/Sessions/PoppedChatWindow.swift")
        #expect(popped.contains("ArchiveButton(agent: agent)"))
        // Its own copy of the action is gone: one button, in one place.
        #expect(!popped.contains("Label(\"Unarchive\""))
        #expect(!popped.contains("Label(\"Archive\""))
    }

    @Test func bothChatsUseTheSameInspectorWithWindowLocalCommands() throws {
        for path in ["Folders/AllProjectsWindow", "Sessions/PoppedChatWindow"] {
            let window = try source("App/Sources/\(path).swift")
            #expect(window.contains("ChatWithInspector(chat: chat"))
            #expect(window.contains("ToolbarItem { SidebarToggle() }"))
        }
        let popped = try source("App/Sources/Sessions/PoppedChatWindow.swift")
        #expect(popped.contains(#".focusedSceneValue(\.poppedFrame, frame)"#))
        let commands = try source("App/Sources/Commands/AgentsCommands.swift")
        #expect(commands.contains("poppedFrame ?? frame"))
    }

    @Test func theSharedButtonUsesTheMenusActions() throws {
        let buttons = try source("App/Sources/AgentList/RenameField.swift")
        let button = try #require(buttons.range(of: "struct ArchiveButton"))
        let body = buttons[button.lowerBound...]
        #expect(body.contains("ArchiveToolbarAction(state: agent.state)"))
        #expect(body.contains("await model.archive(agent.id, andLeave: true)"))
        #expect(body.contains("await model.unarchive(agent.id)"))
    }
}
