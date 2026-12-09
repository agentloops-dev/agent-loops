import AgentsKitCore
import SwiftUI

/// What the runtime takes after a slash, offered while it is being typed.
///
/// The list is the runtime's, not ours: Copilot advertises thirty-odd commands, the
/// Claude adapter advertises the skills that happen to be installed, and both change
/// while a session is running.
struct CommandList: View {
    let commands: [SlashCommand]
    let selected: Int
    let choose: (SlashCommand) -> Void
    @Environment(\.chatSharpened) private var sharpened

    var body: some View {
        if sharpened {
            SuggestionList(count: commands.count, selected: selected) { index in
                let command = commands[index]
                PaperRow("/" + command.name, place: command.description.flatMap { $0.isEmpty ? nil : $0 },
                         lead: { PaperRowIcon(icon: "terminal") }, trailing: { EmptyView() })
                    .paperRowSelected(index == selected)
                    .onTapGesture { choose(command) }
            }
        } else {
            today
        }
    }

    private var today: some View {
        ScrollViewReader { scroller in
            ScrollView {
                VStack(alignment: .leading, spacing: 0) {
                    ForEach(Array(commands.enumerated()), id: \.element.id) { index, command in
                        row(command, isSelected: index == selected)
                            .id(index)
                            .onTapGesture { choose(command) }
                    }
                }
                .padding(6)
            }
            .frame(maxHeight: 220)
            .onChange(of: selected) { scroller.scrollTo(selected, anchor: .center) }
        }
        .paperRaised(in: RoundedRectangle(cornerRadius: Paper.Radius.floating))
    }

    private func row(_ command: SlashCommand, isSelected: Bool) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Text("/" + command.name)
                .appText(.code)
            if let hint = command.inputHint, !hint.isEmpty {
                Text(hint)
                    .appText(.code)
                    .foregroundStyle(.tertiary)
            }
            if let description = command.description, !description.isEmpty {
                Text(description)
                    .appText(.fine)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
            }
            Spacer(minLength: 8)
        }
        .padding(.horizontal, 8)
        .padding(.vertical, 5)
        .frame(maxWidth: .infinity, alignment: .leading)
        .contentShape(Rectangle())
        .background(isSelected ? AnyShapeStyle(Paper.wash) : AnyShapeStyle(.clear),
                    in: RoundedRectangle(cornerRadius: Paper.Radius.control))
    }
}

/// Files under the agent's folders, offered while `@` is being typed.
struct MentionList: View {
    let mentions: [FileMention]
    let selected: Int
    let choose: (FileMention) -> Void
    @Environment(\.chatSharpened) private var sharpened

    var body: some View {
        if sharpened {
            SuggestionList(count: mentions.count, selected: selected) { index in
                let mention = mentions[index]
                PaperRow(mention.name, place: mention.isOwnedDocument ? nil : mention.relativePath,
                         trailingWords: mention.isOwnedDocument ? "owned document" : "file",
                         lead: { PaperRowIcon(icon: mention.isOwnedDocument ? "doc.text" : "doc") },
                         trailing: {
                             Text(mention.isOwnedDocument ? "owned document" : "file")
                                 .appText(.fine)
                                 .foregroundStyle(Paper.tertiary)
                         })
                    .paperRowSelected(index == selected)
                    .onTapGesture { choose(mention) }
            }
        } else {
            today
        }
    }

    private var today: some View {
        ScrollViewReader { scroller in
            ScrollView {
                VStack(alignment: .leading, spacing: 0) {
                    ForEach(Array(mentions.enumerated()), id: \.element.id) { index, mention in
                        HStack(alignment: .firstTextBaseline, spacing: 8) {
                            Text(mention.name).appText(.supporting)
                            Text(mention.relativePath)
                                .appText(.fine)
                                .foregroundStyle(.tertiary)
                                .lineLimit(1)
                            Spacer(minLength: 8)
                        }
                        .padding(.horizontal, 8)
                        .padding(.vertical, 5)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .contentShape(Rectangle())
                        .background(index == selected ? AnyShapeStyle(Paper.wash) : AnyShapeStyle(.clear),
                                    in: RoundedRectangle(cornerRadius: Paper.Radius.control))
                        .id(index)
                        .onTapGesture { choose(mention) }
                    }
                }
                .padding(6)
            }
            .frame(maxHeight: 220)
            .onChange(of: selected) { scroller.scrollTo(selected, anchor: .center) }
        }
        .paperRaised(in: RoundedRectangle(cornerRadius: Paper.Radius.floating))
    }
}

/// The suggestions on the approved design (#8582, "Suggestions"; #8745): a level-1 list 420
/// wide, `radius.card`, rows of 28 (`PaperRow`), at most 8 shown before it scrolls, and a hint
/// row under them. The term typed so far is semibold in each row (`paperRowMatch`).
struct SuggestionList<Row: View>: View {
    let count: Int
    let selected: Int
    @ViewBuilder let row: (Int) -> Row

    /// The most rows shown before the list scrolls.
    static var visibleRows: Int { 8 }
    static var hint: String { "↑↓ choose · ↩ or Tab insert · Esc close" }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ScrollViewReader { scroller in
                ScrollView {
                    VStack(alignment: .leading, spacing: 0) {
                        ForEach(0..<count, id: \.self) { index in
                            row(index).id(index)
                        }
                    }
                    .padding(Paper.Space.xs)
                }
                .frame(height: CGFloat(min(count, Self.visibleRows)) * Paper.Size.rowHeight + 2 * Paper.Space.xs)
                .onChange(of: selected) { scroller.scrollTo(selected, anchor: .center) }
            }
            Divider().overlay(Paper.rule)
            Text(Self.hint)
                .appText(.fine)
                .foregroundStyle(Paper.tertiary)
                .padding(.horizontal, Paper.Space.m)
                .frame(height: Paper.Size.rowHeight)
                .accessibilityHidden(true)
        }
        .frame(width: 420, alignment: .leading)
        .paperRaised(in: RoundedRectangle(cornerRadius: Paper.Radius.card))
        .accessibilityElement(children: .contain)
        .accessibilityLabel(count == 1 ? "1 suggestion" : "\(count) suggestions")
    }
}
