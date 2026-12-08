import Foundation
import Testing
@testable import AgentsKitCore

/// App Settings' rail search (#8751): which rows a search keeps, and what a search with no
/// match says.
@Suite("Settings search")
struct SettingsSearchTests {
    @Test func aRowShowsWhenItsNameMatchesInAnyCase() {
        #expect(SettingsSearch.shows(title: "Sign-ins", group: "You", for: "sign"))
        #expect(SettingsSearch.shows(title: "Sign-ins", group: "You", for: "  SIGN-INS "))
        #expect(!SettingsSearch.shows(title: "Sign-ins", group: "You", for: "voice"))
    }

    @Test func aGroupsNameKeepsEveryRowOfIt() {
        #expect(SettingsSearch.shows(title: "This Mac", group: "Machines", for: "machines"))
        #expect(SettingsSearch.shows(title: "Appearance", group: "This app", keywords: ["dark"], for: "dark"))
    }

    @Test func noWordsShowEveryRow() {
        #expect(SettingsSearch.shows(title: "Voice", group: "This app", for: " "))
    }

    @Test func noMatchNamesTheWordsAndTheOtherPlaces() {
        #expect(SettingsSearch.noMatchTitle(" tools ") == "No Settings Match “tools”")
        #expect(SettingsSearch.elsewhere.contains { $0.hasPrefix("Project Settings (⌥⌘,)") })
        #expect(SettingsSearch.elsewhere.contains { $0.hasPrefix("Folder Settings") })
    }
}
