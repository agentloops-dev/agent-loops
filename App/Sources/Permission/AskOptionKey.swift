import AgentsKitCore
import SwiftUI

/// A chat question's option key by its place (#8740): ⌘1 through ⌘9 for the first nine; with
/// `section-rail` on, ⌥1 through ⌥9 and only on a question of 3 or more options, as ⌘1–⌘8 are
/// the rail's sections then. Later options are click-only.
struct AskOptionKey: ViewModifier {
    @Environment(AppModel.self) private var model
    let index: Int
    /// How many options the question numbers.
    let count: Int

    @ViewBuilder
    func body(content: Content) -> some View {
        if let key = MenuKeys.option(at: index, of: count, rail: model.flags.isOn(.sectionRail)) {
            content.keyboardShortcut(key)
        } else {
            content
        }
    }
}
