import AgentsKitCore
import SwiftUI

/// A select, drawn as a raised paper capsule.
///
/// It reads as the chosen value, open or closed, because that is what you want to see
/// at a glance and a control that changes its own label is a control that moves. The
/// name of the setting is at the top of the list, and in the tooltip.
struct SelectCapsule<Content: View>: View {
    let name: String
    let title: String
    var fitsWidth = false
    var icon: String?
    var textOnly = false
    /// The icon alone for a default choice (#10093): Auto, No worktree. The value is still
    /// the control's accessibility value and is in its tooltip.
    var iconOnly = false
    @ViewBuilder var choices: (@escaping () -> Void) -> Content

    @State private var isOpen = false

    var body: some View {
        Button {
            isOpen = true
        } label: {
            if textOnly {
                Text(title).appText(.fine).lineLimit(1).paperHitArea()
            } else {
                SelectCapsuleLabel(title: showsIconAlone ? "" : title, fitsWidth: fitsWidth) {
                    if let icon { Image(icon: icon).glyph(size: 12).accessibilityHidden(true) }
                }
            }
        }
        .paperRowButton()
        .help(showsIconAlone ? "\(name): \(title)" : name)
        .modifier(IconAloneAccessibility(isOn: showsIconAlone, name: name, value: title))
        .popover(isPresented: $isOpen, arrowEdge: .bottom) {
            VStack(alignment: .leading, spacing: 0) {
                Text(name)
                    .appText(.fine)
                    .foregroundStyle(.secondary)
                    .padding(.horizontal, 8)
                    .padding(.top, 4)
                    .padding(.bottom, 6)
                choices { isOpen = false }
            }
            .padding(6)
            .paperPopover()
            // A popover on a phone too, not a sheet: choosing a model is a glance,
            // and a sheet over the conversation is a trip away from it (033).
            .presentationCompactAdaptation(.popover)
        }
    }

    private var showsIconAlone: Bool { iconOnly && icon != nil && !textOnly }
}

/// The name and value an icon-alone select's hidden title would have said. Only then, so a
/// caller's own label is never stacked over another (stacked labels crash AppKit's accessibility).
private struct IconAloneAccessibility: ViewModifier {
    let isOn: Bool
    let name: String
    let value: String

    func body(content: Content) -> some View {
        if isOn {
            content.accessibilityLabel(name).accessibilityValue(value)
        } else {
            content
        }
    }
}

/// The select pill label, also used by pickers with their own popover or sheet.
struct SelectCapsuleLabel<Leading: View>: View {
    let title: String
    var fitsWidth = false
    @ViewBuilder var leading: Leading

    var body: some View {
        HStack(spacing: 4) {
            leading
            if !title.isEmpty { Text(title).lineLimit(fitsWidth ? 1 : nil) }
            Image(icon: "chevron.down")
                .glyph(size: 8, weight: .semibold)
                .foregroundStyle(.secondary)
                .accessibilityHidden(true)
        }
        .appText(.fine)
        .padding(.horizontal, 10)
        .padding(.vertical, TouchTarget.capsuleVertical)
        .contentShape(Capsule())
        .paperPill()
        .paperHitArea()
        .fixedSize(horizontal: !fitsWidth, vertical: true)
    }
}

/// A setting that is on or off, drawn as the same capsule as a select.
///
/// The Claude adapter sends its fast mode as a two-item menu until the app says it
/// takes booleans, and as this once it does. A thing with two states should look like
/// one thing, not a list of two.
struct BooleanCapsule: View {
    let name: String
    let isOn: Bool
    /// "Fast mode: On" rather than a mark alone, where there is room to say it.
    var saysState = false
    let set: (Bool) -> Void

    var body: some View {
        Button {
            set(!isOn)
        } label: {
            HStack(spacing: 5) {
                Image(icon: isOn ? "checkmark.circle.fill" : "circle")
                    // Decorative: a glyph in a capsule, not text (FR-015).
                    .glyph(size: 10, weight: .semibold)
                    .foregroundStyle(isOn ? AnyShapeStyle(.primary) : AnyShapeStyle(.secondary))
                Text(saysState ? "\(name): \(isOn ? "On" : "Off")" : name)
            }
            .padding(.horizontal, 10)
            .padding(.vertical, TouchTarget.capsuleVertical)
            .contentShape(Capsule())
            .paperPill()
            .paperHitArea()
        }
        .paperRowButton()
        .appText(.fine)
        .fixedSize()
        .help(name)
        .accessibilityValue(isOn ? "on" : "off")
    }
}

/// A heading inside an open select, dividing one list into groups of things that are
/// not the same. The top name is what the setting is; this says which part of it a run
/// of rows belongs to.
struct SelectGroupHeading: View {
    let title: String

    var body: some View {
        Text(title)
            .appText(.fine)
            .foregroundStyle(.secondary)
            .padding(.horizontal, 8)
            .padding(.top, 6)
            .padding(.bottom, 2)
    }
}

/// One line in an open select.
struct SelectChoice: View {
    let title: String
    let description: String?
    let isChosen: Bool
    /// The organisation's mark on a choice its policy refuses (#998): shown, dimmed, not chosen.
    var setBy: DaemonAPI.PolicySetBy?
    /// The description's lines, cut short with "…" past them; nil wraps it (#2659).
    var descriptionLines: Int?
    /// A short mark after the title, such as **follows Settings** (#2658).
    var mark: String?
    let choose: () -> Void

    @State private var isHovered = false

    var body: some View {
        Button(action: choose) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(isChosen ? "✓" : " ")
                    .appText(.code)
                    .foregroundStyle(.secondary)
                VStack(alignment: .leading, spacing: 1) {
                    HStack(alignment: .firstTextBaseline, spacing: 6) {
                        Text(title).appText(.fine)
                            .foregroundStyle(setBy == nil ? AnyShapeStyle(.primary) : AnyShapeStyle(.tertiary))
                        if let mark {
                            Text(mark).appText(.fine).foregroundStyle(.tertiary)
                        }
                    }
                    if let setBy {
                        OrgPolicyLine(mark: setBy)
                    } else if let description, !description.isEmpty {
                        Text(description)
                            .appText(.fine)
                            .foregroundStyle(.secondary)
                            .lineLimit(descriptionLines)
                            .truncationMode(.tail)
                    }
                }
                Spacer(minLength: 12)
            }
            .contentShape(Rectangle())
            .padding(.horizontal, 8)
            .padding(.vertical, TouchTarget.rowVertical)
            .background(isHovered ? AnyShapeStyle(Paper.wash) : AnyShapeStyle(.clear),
                        in: RoundedRectangle(cornerRadius: Paper.Radius.control))
        }
        .paperRowButton()
        .disabled(setBy != nil)
        .onHover { isHovered = $0 && setBy == nil }
    }
}

/// The same controls under a thumb as under a pointer, taller where a thumb has to hit
/// them (033). The look is the Mac's; only the target grows.
enum TouchTarget {
    #if os(iOS)
    /// The pill is `size.pill.touch` (28) high; `paperHitArea()` gives it a 44 tap (#9233).
    static let capsuleVertical: CGFloat = 6
    static let rowVertical: CGFloat = 10
    #else
    static let capsuleVertical: CGFloat = 4
    static let rowVertical: CGFloat = 5
    #endif
}
