import AgentsKitCore
import SwiftUI

// The popover and the help tag of docs/reference/design-system.md, "Controls" (approved at
// #8585, built in #8724).

// MARK: Popover

/// A popover's content on paper (level 1): `raised`, padding `space.l`. The system draws the
/// rule, the shadow, the arrow and the motion, and closes it on Esc or a click outside, with
/// the focus back on what opened it. For more about one thing, next to it (a machine chip, a
/// meter): at most one primary, and never a form of more than 2 fields (then it is a sheet).
struct PaperPopoverContent<Content: View>: View {
    @ViewBuilder let content: () -> Content

    var body: some View {
        VStack(alignment: .leading, spacing: Paper.Space.m) { content() }
            .padding(Paper.Space.l)
            .buttonStyle(.paper)
            .foregroundStyle(Paper.ink)
            .presentationBackground(Paper.raised)
    }
}

extension View {
    /// The design system's popover (level 1, #8585): `PaperPopoverContent` in the system's
    /// popover. Use it in place of a bare `.popover`.
    func paperPopover<Content: View>(isPresented: Binding<Bool>, arrowEdge: Edge = .bottom,
                                     @ViewBuilder content: @escaping () -> Content) -> some View {
        popover(isPresented: isPresented, arrowEdge: arrowEdge) {
            PaperPopoverContent(content: content)
        }
    }

    /// The design system's popover for an item: shown while `item` is not nil.
    func paperPopover<Item: Identifiable, Content: View>(item: Binding<Item?>, arrowEdge: Edge = .bottom,
                                                         @ViewBuilder content: @escaping (Item) -> Content) -> some View {
        popover(item: item, arrowEdge: arrowEdge) { shown in
            PaperPopoverContent { content(shown) }
        }
    }
}

// MARK: Help tag

extension View {
    /// The help tag (#8585): the system's tool tip, with the words of `HelpTag.text`. Every
    /// icon-only control and every off control has one: its name, its key, and why it is off.
    /// It sets no VoiceOver label: an icon-only control sets its own (a second label stacked
    /// on a child's has crashed AppKit).
    ///
    ///     Button(action: close) { Image(icon: "xmark") }
    ///         .helpTag("Close", key: "Esc")
    ///         .accessibilityLabel("Close")
    func helpTag(_ name: String, key: String? = nil, off reason: String? = nil) -> some View {
        help(HelpTag.text(name, key: key, off: reason))
    }
}
