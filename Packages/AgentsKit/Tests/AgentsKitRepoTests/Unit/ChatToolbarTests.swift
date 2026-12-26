import Foundation
import Testing

/// The Mac app has no unit-test target. Its two chat toolbars, the main window's (and a project
/// window's) and a session's own window's, draw the pane button and no Pin, Rename or Archive
/// (#10623): those are in the Session menu and the row, and Session ▸ Rename… opens a sheet.
@Suite("Chat toolbars")
struct ChatToolbarTests {
    private static let root = URL(filePath: #filePath)
        .deletingLastPathComponent().deletingLastPathComponent()
        .deletingLastPathComponent().deletingLastPathComponent()
        .deletingLastPathComponent().deletingLastPathComponent()

    private func source(_ path: String) throws -> String {
        try String(contentsOf: Self.root.appending(path: path), encoding: .utf8)
    }

    @Test func bothChatToolbarsDrawNoPinRenameOrArchive() throws {
        for path in ["Folders/AllProjectsWindow", "Sessions/PoppedChatWindow"] {
            let window = try source("App/Sources/\(path).swift")
            let toolbar = try #require(window.range(of: "private var toolbar: some ToolbarContent"))
            let body = window[toolbar.lowerBound...]
            for gone in ["PinButton(", "RenameButton(", "ArchiveButton("] {
                #expect(!body.contains(gone), "\(path) draws \(gone)")
            }
            // Session ▸ Rename… opens its field over this window's chat.
            #expect(window.contains(".modifier(RenameSheet(agent: agent))"))
        }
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

    @Test func renameSheetOpensForTheSessionMenusPlace() throws {
        let field = try source("App/Sources/AgentList/RenameField.swift")
        let sheet = try #require(field.range(of: "struct RenameSheet"))
        #expect(field[sheet.lowerBound...].contains("Renaming(id: $0.id, place: .ownWindow)"))
        let commands = try source("App/Sources/Commands/AgentsCommands.swift")
        #expect(commands.contains("model.renaming = Renaming(id: agent.id, place: .ownWindow)"))
    }
}
