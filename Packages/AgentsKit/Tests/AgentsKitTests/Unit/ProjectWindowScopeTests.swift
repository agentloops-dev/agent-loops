import Foundation
import Testing
@testable import AgentsKitCore

/// A project window's machine and account cards (#8731): which secret offers it shows, and
/// the settled line of a card answered in another window.
@Suite("Project window scope")
struct ProjectWindowScopeTests {
    @Test func anOfferShowsInTheProjectsWithFoldersOnItsMachine() {
        let known: Set<String> = ["m1", "m2"]
        #expect(ProjectWindowCards.showsOffer(on: "m1", projectMachines: ["m1"], machinesWithFolders: known))
        #expect(!ProjectWindowCards.showsOffer(on: "m2", projectMachines: ["m1"], machinesWithFolders: known))
    }

    @Test func anOfferOnAMachineWithNoFoldersShowsInEveryWindow() {
        #expect(ProjectWindowCards.showsOffer(on: "m3", projectMachines: ["m1"], machinesWithFolders: ["m1", "m2"]))
        #expect(ProjectWindowCards.showsOffer(on: "m3", projectMachines: [], machinesWithFolders: []))
    }

    @Test func aCardAnsweredInAnotherWindowSettlesForFourSeconds() {
        let start = Date(timeIntervalSince1970: 1000)
        var cards = SettledCards()
        cards.update(["join:1": "Join request", "offer:2": "Secret offer"], at: start, inFront: false)
        #expect(cards.shown(at: start).isEmpty)

        cards.update(["offer:2": "Secret offer"], at: start + 1, inFront: false)
        #expect(cards.shown(at: start + 1).map(\.id) == ["join:1"])
        #expect(cards.shown(at: start + 4.9).map(\.what) == ["Join request"])
        #expect(cards.shown(at: start + 5).isEmpty)
        #expect(cards.nextChange == start + 5)

        cards.update(["offer:2": "Secret offer"], at: start + 5, inFront: false)
        #expect(cards.nextChange == nil)
    }

    @Test func aCardAnsweredHereLeavesWithNoLine() {
        let start = Date(timeIntervalSince1970: 1000)
        var cards = SettledCards()
        cards.update(["join:1": "Join request"], at: start, inFront: true)
        cards.update([:], at: start + 1, inFront: true)
        #expect(cards.shown(at: start + 1).isEmpty)
        #expect(cards.present.isEmpty)
    }

    @Test func aCardThatComesBackTakesItsLineAway() {
        let start = Date(timeIntervalSince1970: 1000)
        var cards = SettledCards()
        cards.update(["lock:this": "Machine lock"], at: start, inFront: false)
        cards.update([:], at: start + 1, inFront: false)
        cards.update(["lock:this": "Machine lock"], at: start + 2, inFront: false)
        #expect(cards.shown(at: start + 2).isEmpty)
    }
}
