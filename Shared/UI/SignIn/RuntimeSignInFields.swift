#if os(macOS)
import AppKit
#else
import UIKit
#endif
import AgentsKitCore
import SwiftUI

extension DaemonAPI.RuntimeSignInStep {
    /// Grok supplies a link with the code already in it. Keep the provider's URL as given.
    var separateUserCode: String? {
        guard let userCode else { return nil }
        let query = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems
        return query?.contains { $0.name == "user_code" && $0.value == userCode } == true ? nil : userCode
    }

    var canRequestNewCode: Bool { userCode != nil || wantsCode }
}

/// Opens a runtime sign-in link and copies the code if the page needs it separately.
struct SignInLinkRow: View {
    @Environment(\.openURL) private var openURL
    let step: DaemonAPI.RuntimeSignInStep

    var body: some View {
        Link(destination: step.url) {
            Text(RuntimeSignInWords.openSignInPage)
                .underline()
                .foregroundStyle(.tint)
        }
        .environment(\.openURL, OpenURLAction { _ in
            if let code = step.separateUserCode { Clipboard.copy(code) }
            openURL(step.url)
            return .handled
        })
    }
}

/// Sends the pasted code straight to sign-in without putting it in the view.
struct PastedCodeField: View {
    let busy: Bool
    let submit: (String) -> Void

    #if os(macOS)
    /// Whether the field holds the Mac's keyboard focus, for its ring.
    @State private var focused = false
    #endif

    var body: some View {
        HStack(spacing: 8) {
            field
            paste
        }
        .disabled(busy)
    }

    private var field: some View {
        Text(RuntimeSignInWords.codeLabel)
            .foregroundStyle(.tertiary)
            .lineLimit(1).truncationMode(.middle)
            .frame(maxWidth: .infinity, alignment: .leading)
            #if os(macOS)
            .padding(.horizontal, 8)
            .padding(.vertical, 5)
            .paperWell(in: RoundedRectangle(cornerRadius: Paper.Radius.control))
            .overlay(RoundedRectangle(cornerRadius: Paper.Radius.control)
                .strokeBorder(focused ? Paper.accent : Paper.rule, lineWidth: focused ? 2 : 1))
            // A `.focusable()` Text took no focus from a click and `pasteDestination` got no
            // ⌘V on the Mac (#8293): an AppKit view under the field takes the click as first
            // responder and answers Edit ▸ Paste and ⌘V, reading the pasteboard as the
            // Paste Code button does.
            .overlay(PasteTarget(focused: $focused) { take($0) })
            #else
            .focusable()
            .pasteDestination(for: String.self) { strings in
                Task { @MainActor in take(strings.first) }
            }
            #endif
    }

    @ViewBuilder private var paste: some View {
        #if os(macOS)
        Button {
            take(NSPasteboard.general.string(forType: .string))
        } label: {
            Image(icon: "doc.on.clipboard")
        }
        .paperIconButton(.borderless)
        .help(RuntimeSignInWords.pasteCodeLabel)
        .accessibilityLabel(RuntimeSignInWords.pasteCodeLabel)
        #else
        // The system's own button, so iOS does not ask "Allow Paste" each time.
        PasteButton(payloadType: String.self) { strings in
            Task { @MainActor in take(strings.first) }
        }
        .labelStyle(.iconOnly)
        .buttonBorderShape(.capsule)
        .accessibilityLabel(RuntimeSignInWords.pasteCodeLabel)
        #endif
    }

    private func take(_ text: String?) {
        guard !busy, let text = text?.trimmingCharacters(in: .whitespacesAndNewlines), !text.isEmpty else { return }
        submit(text)
    }
}

#if os(macOS)
/// The Mac's paste target for the Code field (#8293): first responder on a click, it takes
/// the `paste:` action that Edit ▸ Paste and ⌘V send, and holds no text of its own.
private struct PasteTarget: NSViewRepresentable {
    @Binding var focused: Bool
    let paste: (String?) -> Void

    func makeNSView(context: Context) -> PasteTargetView {
        let view = PasteTargetView()
        view.setAccessibilityElement(false)
        return view
    }

    func updateNSView(_ view: PasteTargetView, context: Context) {
        view.onPaste = paste
        view.focusChanged = { focused = $0 }
    }
}

final class PasteTargetView: NSView, NSMenuItemValidation {
    var onPaste: (String?) -> Void = { _ in }
    var focusChanged: (Bool) -> Void = { _ in }

    override var acceptsFirstResponder: Bool { true }
    override func acceptsFirstMouse(for event: NSEvent?) -> Bool { true }

    override func mouseDown(with event: NSEvent) {
        window?.makeFirstResponder(self)
    }

    override func becomeFirstResponder() -> Bool {
        focusChanged(true)
        return true
    }

    override func resignFirstResponder() -> Bool {
        focusChanged(false)
        return true
    }

    @objc func paste(_ sender: Any?) {
        onPaste(NSPasteboard.general.string(forType: .string))
    }

    func validateMenuItem(_ item: NSMenuItem) -> Bool {
        item.action == #selector(paste(_:)) ? NSPasteboard.general.string(forType: .string) != nil : false
    }
}
#endif
