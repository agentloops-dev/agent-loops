import AppKit
import Carbon
import SwiftUI

/// Registers just one key with macOS. The app does not need to monitor keys in other apps.
@MainActor @Observable
final class BackgroundStartShortcut {
    static let shared = BackgroundStartShortcut()

    private static let defaultsKey = "backgroundStartShortcut"
    private static let signature: OSType = 0x42475354 // BGST
    private var handler: EventHandlerRef?
    private var registration: EventHotKeyRef?
    private var eventID: UInt32 = 0
    private var previousApp: NSRunningApplication?
    var openWindow: (() -> Void)?

    private(set) var shortcut: Shortcut?
    private(set) var isRegistered = false

    struct Shortcut: Codable, Equatable {
        let keyCode: UInt32
        let modifiers: UInt32
        let label: String

        init?(event: NSEvent) {
            let flags = event.modifierFlags
            guard !flags.intersection([.command, .control, .option]).isEmpty,
                  let character = event.charactersIgnoringModifiers?.first else { return nil }

            let modifierKeys: [(NSEvent.ModifierFlags, Int, String)] = [
                (.control, controlKey, "⌃"), (.option, optionKey, "⌥"),
                (.shift, shiftKey, "⇧"), (.command, cmdKey, "⌘"),
            ]
            var carbon: UInt32 = 0
            var prefix = ""
            for (flag, mask, glyph) in modifierKeys where flags.contains(flag) {
                carbon |= UInt32(mask)
                prefix += glyph
            }
            keyCode = UInt32(event.keyCode)
            modifiers = carbon
            let value = character.unicodeScalars.first?.value ?? 0
            let keyLabel: String
            switch Int(value) {
            case NSF1FunctionKey...NSF35FunctionKey: keyLabel = "F\(Int(value) - NSF1FunctionKey + 1)"
            case NSHomeFunctionKey: keyLabel = "Home"
            case NSEndFunctionKey: keyLabel = "End"
            case NSPageUpFunctionKey: keyLabel = "Page Up"
            case NSPageDownFunctionKey: keyLabel = "Page Down"
            default: keyLabel = KeyboardShortcut(KeyEquivalent(character), modifiers: []).glyphs
            }
            guard !keyLabel.unicodeScalars.contains(where: { CharacterSet.controlCharacters.contains($0) }) else {
                return nil
            }
            label = prefix + keyLabel
        }
    }

    private init() {
        if let stored = WindowDefaults.store.data(forKey: Self.defaultsKey) {
            shortcut = try? JSONDecoder().decode(Shortcut.self, from: stored)
        }
    }

    func start() {
        guard handler == nil else { return }
        var event = EventTypeSpec(eventClass: OSType(kEventClassKeyboard), eventKind: UInt32(kEventHotKeyReleased))
        InstallEventHandler(GetApplicationEventTarget(), { _, event, _ in
            var id = EventHotKeyID()
            let status = GetEventParameter(event, EventParamName(kEventParamDirectObject), EventParamType(typeEventHotKeyID),
                                           nil, MemoryLayout<EventHotKeyID>.size, nil, &id)
            guard status == noErr else { return status }
            return MainActor.assumeIsolated { BackgroundStartShortcut.shared.handle(id) }
        }, 1, &event, nil, &handler)
        if let shortcut { isRegistered = register(shortcut) }
    }

    /// Keep the old registration and saved value if macOS rejects the new key.
    func set(_ shortcut: Shortcut) -> Bool {
        if self.shortcut == shortcut, isRegistered { return true }
        guard let data = try? JSONEncoder().encode(shortcut), register(shortcut) else { return false }
        self.shortcut = shortcut
        isRegistered = true
        // store-bounds: not a store: one fixed key for one shortcut, replaced on each change.
        WindowDefaults.store.set(data, forKey: Self.defaultsKey)
        return true
    }

    func clear() {
        if let registration { UnregisterEventHotKey(registration) }
        registration = nil
        shortcut = nil
        isRegistered = false
        WindowDefaults.store.removeObject(forKey: Self.defaultsKey)
    }

    private func register(_ shortcut: Shortcut) -> Bool {
        guard handler != nil else { return false }
        let nextID = eventID &+ 1
        var nextRegistration: EventHotKeyRef?
        let status = RegisterEventHotKey(shortcut.keyCode, shortcut.modifiers,
                                         EventHotKeyID(signature: Self.signature, id: nextID),
                                         GetApplicationEventTarget(), OptionBits(kEventHotKeyExclusive), &nextRegistration)
        guard status == noErr, let nextRegistration else { return false }
        if let registration { UnregisterEventHotKey(registration) }
        registration = nextRegistration
        eventID = nextID
        return true
    }

    private func handle(_ id: EventHotKeyID) -> OSStatus {
        guard id.signature == Self.signature, id.id == eventID, registration != nil else {
            return OSStatus(eventNotHandledErr)
        }
        guard let openWindow else { return OSStatus(eventNotHandledErr) }
        if let front = NSWorkspace.shared.frontmostApplication, front != .current {
            previousApp = front
        }
        openWindow()
        NSApp.activate()
        return noErr
    }

    func restoreFocus() {
        let app = previousApp
        previousApp = nil
        guard NSApp.isActive, let app, !app.isTerminated else { return }
        NSApp.yieldActivation(to: app)
        app.activate()
    }
}
