import AgentsKitCore
import AppKit

/// The active Dock tile uses the bundle icon. The other states use the Dragon Rider artwork.
/// Finder, Launchpad and ⌘-Tab keep the bundle's icon: macOS gives the app only the Dock.
@MainActor
enum DockMood {
    static func show(_ mood: IconMood) {
        switch mood {
        case .happy: NSApp.applicationIconImage = nil
        case .asleep: NSApp.applicationIconImage = NSImage(named: "DockAsleep")
        case .quizzical: NSApp.applicationIconImage = NSImage(named: "DockQuizzical")
        }
    }
}
