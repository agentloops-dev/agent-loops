import AppKit
import SwiftUI
import Testing
@testable import Agents

/// A busy paper button takes no key (#9143): New Machine's primary kept its Return while it
/// made a machine, so a second Return made a second machine, which a provider can charge for.
@MainActor
@Suite("Busy paper buttons")
struct PaperBusyTests {
    /// What the button reads from the environment (not its label's drawing, which a busy
    /// button draws as on).
    private final class Seen {
        var isEnabled: Bool?
    }

    private struct Probe: View {
        let seen: Seen
        @Environment(\.isEnabled) private var isEnabled

        var body: some View {
            seen.isEnabled = isEnabled
            return Color.clear
        }
    }

    /// Draws a default button with `paperBusy(busy)`, as New Machine's primary is, and says
    /// whether it is on. An off button takes no click and no Return.
    private func isOn(busy: Bool) -> Bool? {
        let seen = Seen()
        let button = Button("Create machine") {}
            .buttonStyle(.paperProminent)
            .keyboardShortcut(.defaultAction)
            .background(Probe(seen: seen))
            .paperBusy(busy, verb: "Creating…")
        let host = NSHostingView(rootView: button)
        host.frame = NSRect(x: 0, y: 0, width: 200, height: 40)
        host.layoutSubtreeIfNeeded()
        return seen.isEnabled
    }

    @Test func aBusyPrimaryIsOff() {
        #expect(isOn(busy: true) == false)
    }

    @Test func anIdlePrimaryIsOn() {
        #expect(isOn(busy: false) == true)
    }

    /// Presses Return in a window that shows the default button, and counts its actions.
    private func returnPresses(busy: Bool) -> Int {
        var pressed = 0
        let button = Button("Create machine") { pressed += 1 }
            .buttonStyle(.paperProminent)
            .keyboardShortcut(.defaultAction)
            .paperBusy(busy, verb: "Creating…")
        let window = NSWindow(contentRect: NSRect(x: 0, y: 0, width: 200, height: 40),
                              styleMask: [.titled], backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        window.contentView = NSHostingView(rootView: button)
        window.contentView?.layoutSubtreeIfNeeded()
        defer { window.close() }
        let event = NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: [],
                                     timestamp: 0, windowNumber: window.windowNumber, context: nil,
                                     characters: "\r", charactersIgnoringModifiers: "\r",
                                     isARepeat: false, keyCode: 36)
        if let event { _ = window.performKeyEquivalent(with: event) }
        return pressed
    }

    @Test func returnPressesAnIdlePrimary() {
        #expect(returnPresses(busy: false) == 1)
    }

    @Test func returnDoesNotPressABusyPrimary() {
        #expect(returnPresses(busy: true) == 0)
    }

    /// The guard in New Machine's `press()` and `makeNow()`: while one make works, a second
    /// does not start; after it ends, the next one does (Try Again).
    @Test func aSecondMakeWhileOneWorksDoesNotStart() {
        var work = OneAtATime()
        let first = work.begin()
        #expect(first)
        #expect(work.isOn)
        let second = work.begin()
        #expect(!second)
        work.end()
        #expect(!work.isOn)
        let again = work.begin()
        #expect(again)
    }
}
