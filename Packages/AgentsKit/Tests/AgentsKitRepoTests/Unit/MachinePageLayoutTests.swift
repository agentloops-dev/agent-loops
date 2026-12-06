import Foundation
import Testing

struct MachinePageLayoutTests {
    private struct Layout: Decodable {
        struct Group: Decodable, Equatable {
            let id: String
            let sections: [String]
        }

        let groups: [Group]
    }

    @Test func swiftTableMatchesDesign() throws {
        let root = DesignTokensTests.root
        let design = try JSONDecoder().decode(
            Layout.self, from: Data(contentsOf: root.appending(path: "design/machine-page-layout.json"))
        )
        // The app targets compile Shared/UI directly. Read their table as source,
        // as the other repo tests do for shared Swift declarations.
        let swift = try DesignTokensTests.source("Shared/UI/MachinePageLayout.swift")
        let table = try #require(DesignTokensTests.block(swift, from: "static let groups: [Group] = [", to: "\n    ]"))
        let groups = try table.split(whereSeparator: \.isNewline).map { line in
            let row = try #require(line.wholeMatch(of: /\s*Group\(id: \.(\w+), sections: \[(.*)\]\),/))
            let sections = try row.2.split(separator: ",").map { entry in
                let section = try #require(entry.wholeMatch(of: /\s*\.(\w+)\s*/))
                return String(section.1)
            }
            return Layout.Group(id: String(row.1), sections: sections)
        }
        #expect(groups == design.groups)
    }
}
