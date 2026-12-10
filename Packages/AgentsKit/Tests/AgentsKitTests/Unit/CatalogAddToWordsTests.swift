import Foundation
import Testing
@testable import AgentsKitCore

/// What the Catalog sheets and New Meeting say for one project (#8759). Made-up names only.
@Suite("Catalog Add to words")
struct CatalogAddToWordsTests {
    @Test("Add to names the project or You, never a path")
    func choices() {
        #expect(CatalogAddToWords.project("shop") == "shop (this project)")
        #expect(CatalogAddToWords.you == "You (every project)")
    }

    @Test("The field note gives the path and whose sessions get it")
    func notes() {
        #expect(CatalogAddToWords.note(.connector, project: "shop", folder: "shop-web")
            == "Written to .agents/mcp.json of shop-web. It starts in shop's sessions only.")
        #expect(CatalogAddToWords.note(.connector, project: nil, folder: nil)
            == "Written to ~/.agents/mcp.json. It starts in every project's sessions.")
        #expect(CatalogAddToWords.note(.skill, project: nil, folder: nil)
            == "Written to ~/.agents/skills. Every project's sessions can use it.")
        #expect(CatalogAddToWords.note(.persona, project: "shop", folder: "shop-web")
            == "Written to .agents/personas of shop-web. Only shop's sessions can use it.")
    }

    @Test("The search's states")
    func states() {
        #expect(CatalogAddToWords.noMatch(.connector, query: " zendesk-v2 ") == "No connectors match “zendesk-v2”")
        #expect(CatalogAddToWords.noMatchLine(.connector) == "Try another registry, or Add by Hand…")
        #expect(CatalogAddToWords.unreachable("registry.example") == "Cannot reach registry.example")
        #expect(CatalogAddToWords.Kind.skill.addButton == "Add Skill")
    }

    @Test("The script warning names a few scripts and counts many")
    func scripts() {
        #expect(CatalogAddToWords.scriptWarning(["scripts/run.sh"]).hasPrefix("This skill runs a script on your machines: scripts/run.sh"))
        #expect(CatalogAddToWords.scriptWarning(["a", "b", "c", "d"]) == "This skill runs 4 scripts on your machines.")
    }

    @Test("New meeting in one project")
    func meeting() {
        #expect(MeetingLines.sheetTitle(in: "shop") == "New meeting in shop")
        #expect(MeetingLines.folderRow("shop-web", machine: "This Mac") == "shop-web · This Mac")
        #expect(MeetingLines.startFailed(" no microphone ") == "The meeting did not start: no microphone")
        #expect(MeetingLines.startFailed("") == "The meeting did not start.")
    }
}
