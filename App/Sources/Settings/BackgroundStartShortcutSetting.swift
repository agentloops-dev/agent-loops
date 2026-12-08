import AppKit
import Carbon
import SwiftUI

struct BackgroundStartShortcutSetting: View {
    @Environment(\.appearsActive) private var appearsActive
    @State private var monitor: Any?
    @State private var error: String?

    private var hotKey: BackgroundStartShortcut { .shared }

    var body: some View {
        Section {
            LabeledContent("New session in background, from any app") {
                HStack {
                    Button(monitor == nil ? hotKey.shortcut?.label ?? "Record Shortcut" : "Press Shortcut") {
                        if monitor == nil { record() } else { stopRecording() }
                    }
                    .buttonStyle(.paper)
                    .accessibilityLabel("Record shortcut for New session in background")
                    .accessibilityValue(monitor == nil ? hotKey.shortcut?.label ?? "None" : "Recording")
                    if hotKey.shortcut != nil {
                        Button("Clear") {
                            stopRecording()
                            hotKey.clear()
                            error = nil
                        }
                        .buttonStyle(.paper)
                        .accessibilityLabel("Clear shortcut for New session in background")
                    }
                }
            }
            if let error {
                Text(error).foregroundStyle(.secondary)
            } else if hotKey.shortcut != nil, !hotKey.isRegistered {
                Text("This shortcut is unavailable. Choose a different shortcut.")
                    .foregroundStyle(.secondary)
            }
        } header: {
            Text("Keyboard")
        }
        .onChange(of: appearsActive) { _, active in
            if !active { stopRecording() }
        }
        .onDisappear { stopRecording() }
    }

    private func record() {
        error = nil
        monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { event in
            MainActor.assumeIsolated {
                if !event.isARepeat { capture(event) }
            }
            return nil
        }
    }

    private func capture(_ event: NSEvent) {
        if event.keyCode == kVK_Escape {
            stopRecording()
            return
        }
        guard let shortcut = BackgroundStartShortcut.Shortcut(event: event) else {
            error = "Press a key with Command, Control, or Option."
            return
        }
        stopRecording()
        if shortcut.label == MenuKeys.newBackgroundSession.glyphs {
            error = "Choose a different shortcut. Shift-Command-N works in this app."
        } else if hotKey.set(shortcut) {
            error = nil
        } else {
            error = "This shortcut is unavailable. Choose a different shortcut."
        }
    }

    private func stopRecording() {
        if let monitor { NSEvent.removeMonitor(monitor) }
        monitor = nil
    }
}
