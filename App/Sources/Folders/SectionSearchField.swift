import AgentsKitCore
import AppKit
import SwiftUI

/// The list's search field (#8564), under its top line: the system's sidebar field always goes
/// to the top of the column, above the top line, so the list draws a rounded field as Open
/// Project's is.
struct SectionSearchField: View {
    @Binding var query: String
    /// The section it searches (#8739): only the one on show.
    var section: SectionRail.Section = .sessions
    /// The words in the empty field, for a list that is not a section's: App Settings' rail (#8751).
    var placeholder: String?
    /// Where ⌘F puts the focus, for a window that has no Find menu item of its own (#8751).
    var focus: FocusState<Bool>.Binding?
    /// The window's, for Find Session (⌥⌘F, #8740), which puts the keyboard here.
    @Environment(WindowRequests.self) private var requests: WindowRequests?
    @FocusState private var focused: Bool

    private var prompt: String {
        placeholder ?? (section == .sessions ? "Search" : SectionSearch.prompt(section))
    }

    var body: some View {
        HStack(spacing: Paper.Space.xs) {
            Image(icon: "magnifyingglass")
                .foregroundStyle(Paper.tertiary)
                .accessibilityHidden(true)
            field
            if !query.isEmpty {
                PaperIconButton("Clear the search", icon: "xmark.circle.fill", look: .inField) { query = "" }
            }
        }
        .appText(.supporting)
        .padding(.horizontal, Paper.Space.s)
        .frame(height: Paper.Size.rowHeight)
        .background(Paper.well, in: RoundedRectangle(cornerRadius: Paper.Radius.control))
        .overlay(RoundedRectangle(cornerRadius: Paper.Radius.control).strokeBorder(Paper.rule, lineWidth: 1))
        .padding(.horizontal, Paper.Space.m)
        .padding(.bottom, Paper.Space.s)
        .onChange(of: requests?.wantsSessionSearchFocus ?? false, initial: true) { _, wants in
            guard wants else { return }
            requests?.wantsSessionSearchFocus = false
            if let focus { focus.wrappedValue = true } else { focused = true }
        }
    }

    @ViewBuilder
    private var field: some View {
        let field = TextField(prompt, text: $query)
            .textFieldStyle(.plain)
            .accessibilityLabel(prompt)
        if let focus { field.focused(focus) } else { field.focused($focused) }
    }
}
