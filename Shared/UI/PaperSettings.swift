import SwiftUI

// The settings section and row (#8725, epic #8718; `docs/reference/design-system.md`, "Controls"
// and "Sheets and settings (Approved, #8585)"). They take the place of `Form` + `Section` on a
// settings page: the label on the left, a help line under it, the control on the right. The Mac
// and the Remote (#9235: inset groups in a large-detent sheet, "iPhone and iPad (Approved,
// #9120)") draw them; the web follows in the port epic of #8718.

/// A group of settings: a sentence-case header in the `label` step, then its rows on one
/// `raised` card with a rule between them, and an optional note under the card.
struct PaperSettingsSection<Content: View>: View {
    let title: String
    var note: String?
    @ViewBuilder var content: Content

    init(_ title: String, note: String? = nil, @ViewBuilder content: () -> Content) {
        self.title = title
        self.note = note
        self.content = content()
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Paper.Space.s) {
            Text(title)
                .appText(.label)
                .foregroundStyle(Paper.secondary)
                .padding(.horizontal, Paper.Space.m)
                .accessibilityAddTraits(.isHeader)
            VStack(alignment: .leading, spacing: 0) {
                Group(subviews: content) { rows in
                    ForEach(Array(rows.enumerated()), id: \.element.id) { index, row in
                        if index > 0 {
                            Paper.rule.frame(height: 1).padding(.leading, Paper.Space.m)
                        }
                        row
                    }
                }
            }
            .background(Paper.raised, in: RoundedRectangle(cornerRadius: Paper.Radius.card))
            .overlay(RoundedRectangle(cornerRadius: Paper.Radius.card).strokeBorder(Paper.rule))
            if let note {
                Text(note)
                    .appText(.fine)
                    .foregroundStyle(Paper.tertiary)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.horizontal, Paper.Space.m)
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel(title)
    }
}

/// What a settings row is doing. A setting applies at once, so its row shows the save.
enum PaperSettingState: Equatable, Sendable {
    /// The person can change it.
    case ready
    /// The change is being saved: a spinner after the control, which takes no clicks.
    case saving
    /// The save failed. The caller puts the value back; the row says why in a field note.
    case failed(String)
    /// Someone else set it: a lock and who ("Set by the policy of Acme"); the control is off.
    case locked(by: String)

    var isLocked: Bool { if case .locked = self { true } else { false } }
}

/// One setting: the label on the left, a help line under it, the control on the right. A
/// checkbox row puts the checkbox before the label, as the Mac does. Make one with a switch
/// (`isOn:`), a checkbox (`checked:`), a radio group or a segmented control (`selection:`),
/// or any control of your own (`control:`).
struct PaperSettingsRow<Control: View>: View {
    let label: String
    var help: String?
    var state: PaperSettingState = .ready
    var placement: Placement = .trailing
    @ViewBuilder var control: Control

    /// Where the control is: after the words (a switch, a picker) or before them (a checkbox).
    /// A radio group's choices are on more than one line, so the words are at its top.
    enum Placement { case trailing, leading, trailingTop }

    init(_ label: String, help: String? = nil, state: PaperSettingState = .ready,
         @ViewBuilder control: () -> Control) {
        self.init(label, help: help, state: state, placement: .trailing, control: control())
    }

    fileprivate init(_ label: String, help: String?, state: PaperSettingState, placement: Placement, control: Control) {
        self.label = label
        self.help = help
        self.state = state
        self.placement = placement
        self.control = control
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Paper.Space.xs) {
            switch placement {
            case .leading:
                // The checkbox's own label is the words, so a click on them changes it too.
                HStack(alignment: .top, spacing: Paper.Space.m) {
                    control.disabled(state != .ready)
                    Spacer(minLength: 0)
                    saving
                }
            case .trailing, .trailingTop:
                HStack(alignment: placement == .trailingTop ? .top : .center, spacing: Paper.Space.m) {
                    PaperSettingsWords(label: label, help: help, state: state)
                    Spacer(minLength: 0)
                    control
                        .labelsHidden()
                        .accessibilityHint(help ?? "")
                        .disabled(state != .ready)
                    saving
                }
            }
            if case .failed(let why) = state {
                FieldNote(tone: .failure, text: why)
            }
        }
        .padding(.horizontal, Paper.Space.m)
        .padding(.vertical, Paper.Space.s)
        .frame(minHeight: Paper.SettingsRow.height)
    }

    /// The spinner after the control while it saves. Its place is always kept, so the control
    /// does not move when a save starts.
    private var saving: some View {
        ProgressView()
            .controlSize(.mini)
            .frame(width: Paper.SettingsRow.spinner, height: Paper.SettingsRow.spinner)
            .opacity(state == .saving ? 1 : 0)
            .accessibilityHidden(state != .saving)
            .accessibilityLabel("Saving")
    }
}

/// A settings row's words: the label in `supporting` ink, the help line in `fine` secondary,
/// and for a locked setting the lock and who set it in `fine` tertiary.
struct PaperSettingsWords: View {
    let label: String
    var help: String?
    var state: PaperSettingState = .ready

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(label)
                .appText(.supporting)
                .foregroundStyle(Paper.ink)
            if let help {
                Text(help)
                    .appText(.fine)
                    .foregroundStyle(Paper.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if case .locked(let who) = state {
                Label {
                    Text(who)
                } icon: {
                    Image(icon: "lock")
                }
                .appText(.fine)
                .foregroundStyle(Paper.tertiary)
            }
        }
        .multilineTextAlignment(.leading)
    }
}

extension Paper {
    /// The settings row's sizes (#8725).
    enum SettingsRow {
        /// The least height of a row: `row.height-two-line`, so a row with a help line and one
        /// without are the same height.
        static let height: CGFloat = 46
        /// The spinner after a control that is saving.
        static let spinner: CGFloat = 12
    }
}

/// A settings row's switch: the system's, with its label kept for VoiceOver.
struct PaperSettingsSwitch: View {
    let label: String
    @Binding var isOn: Bool

    var body: some View {
        Toggle(label, isOn: $isOn).toggleStyle(.switch)
    }
}

/// A settings row's checkbox: the system's, with the row's words as its label.
struct PaperSettingsCheckbox: View {
    let label: String
    var help: String?
    var state: PaperSettingState
    @Binding var isOn: Bool

    var body: some View {
        Toggle(isOn: $isOn) {
            PaperSettingsWords(label: label, help: help, state: state)
        }
        #if os(macOS)
        .toggleStyle(.checkbox)
        #else
        .toggleStyle(PaperTouchCheckbox())
        #endif
    }
}

/// A settings row's radio group (one of 2–5 choices that need words) or segmented control.
struct PaperSettingsChoice<Value: Hashable>: View {
    enum Style { case radioGroup, segmented }

    let label: String
    let style: Style
    @Binding var selection: Value
    let choices: [(value: Value, title: String)]

    var body: some View {
        let picker = Picker(label, selection: $selection) {
            ForEach(choices, id: \.value) { choice in
                Text(choice.title).tag(choice.value)
            }
        }
        switch style {
        #if os(macOS)
        case .radioGroup: picker.pickerStyle(.radioGroup)
        #else
        // iOS has no radio group: the choices are a menu after the words.
        case .radioGroup: picker.pickerStyle(.menu)
        #endif
        case .segmented: picker.pickerStyle(.segmented).fixedSize()
        }
    }
}

extension PaperSettingsRow where Control == PaperSettingsSwitch {
    /// A switch: one setting that applies at once.
    init(_ label: String, help: String? = nil, isOn: Binding<Bool>, state: PaperSettingState = .ready) {
        self.init(label, help: help, state: state, placement: .trailing,
                  control: PaperSettingsSwitch(label: label, isOn: isOn))
    }
}

extension PaperSettingsRow where Control == PaperSettingsCheckbox {
    /// A checkbox before the words: to pick items in a list.
    init(_ label: String, help: String? = nil, checked: Binding<Bool>, state: PaperSettingState = .ready) {
        self.init(label, help: help, state: state, placement: .leading,
                  control: PaperSettingsCheckbox(label: label, help: help, state: state, isOn: checked))
    }
}

extension PaperSettingsRow {
    /// A radio group or a segmented control: one of a few choices.
    init<Value: Hashable>(_ label: String, help: String? = nil, selection: Binding<Value>,
                          choices: [(value: Value, title: String)],
                          style: PaperSettingsChoice<Value>.Style, state: PaperSettingState = .ready)
    where Control == PaperSettingsChoice<Value> {
        self.init(label, help: help, state: state, placement: style == .radioGroup ? .trailingTop : .trailing,
                  control: PaperSettingsChoice(label: label, style: style, selection: selection, choices: choices))
    }
}

#if os(iOS)
/// A checkbox on iPhone and iPad, which have none (#9235): the `square` icon, ticked when it is
/// on, before the words, with the whole row as the 44 pt target.
struct PaperTouchCheckbox: ToggleStyle {
    func makeBody(configuration: Configuration) -> some View {
        Button {
            configuration.isOn.toggle()
        } label: {
            HStack(alignment: .top, spacing: Paper.Space.s) {
                Image(icon: configuration.isOn ? "checkmark.square" : "square")
                    .foregroundStyle(configuration.isOn ? Paper.accent : Paper.secondary)
                    .accessibilityHidden(true)
                configuration.label
            }
            .frame(minHeight: Paper.Size.hit, alignment: .leading)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(configuration.isOn ? .isSelected : [])
        .accessibilityValue(configuration.isOn ? "On" : "Off")
    }
}
#endif

/// A settings row that opens a page (#9235): the icon, the words, a short value ("Asks only"),
/// and a chevron, as one button. A locked row still opens, to show what is set and who set it;
/// a failed row says why under the words. On the Remote, Settings' groups are these rows.
struct PaperSettingsLink<Destination: View>: View {
    let label: String
    var icon: String?
    var help: String?
    var value: String?
    var state: PaperSettingState = .ready
    @ViewBuilder var destination: () -> Destination

    init(_ label: String, icon: String? = nil, help: String? = nil, value: String? = nil,
         state: PaperSettingState = .ready, @ViewBuilder destination: @escaping () -> Destination) {
        self.label = label
        self.icon = icon
        self.help = help
        self.value = value
        self.state = state
        self.destination = destination
    }

    var body: some View {
        NavigationLink(destination: destination) {
            VStack(alignment: .leading, spacing: Paper.Space.xs) {
                HStack(alignment: .center, spacing: Paper.Space.m) {
                    if let icon {
                        Image(icon: icon)
                            .foregroundStyle(Paper.secondary)
                            .accessibilityHidden(true)
                    }
                    PaperSettingsWords(label: label, help: help, state: state)
                    Spacer(minLength: 0)
                    if let value {
                        Text(value)
                            .appText(.supporting)
                            .foregroundStyle(Paper.secondary)
                            .lineLimit(1)
                    }
                    Image(icon: "chevron.right")
                        .appText(.fine)
                        .foregroundStyle(Paper.tertiary)
                        .accessibilityHidden(true)
                }
                if case .failed(let why) = state {
                    FieldNote(tone: .failure, text: why)
                }
            }
            .padding(.horizontal, Paper.Space.m)
            .padding(.vertical, Paper.Space.s)
            .frame(minHeight: Paper.SettingsRow.height)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .combine)
    }
}
