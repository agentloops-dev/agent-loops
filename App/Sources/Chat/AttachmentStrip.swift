import AgentsKitCore
import AppKit
import SwiftUI

/// What is going with the next prompt, above the field, each with a way to take it off.
struct AttachmentStrip: View {
    let attachments: [Attachment]
    let refusal: (Attachment) -> String?
    let remove: (Attachment) -> Void
    /// The chat on the approved design (#8745, flag `chat-sharpened`): chips in a `well`.
    var sharpened = false

    var body: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                ForEach(attachments) { attachment in
                    if sharpened {
                        AttachmentChip(attachment: attachment, refusal: refusal(attachment)) { remove(attachment) }
                    } else {
                        todayChip(attachment)
                    }
                }
            }
            .padding(.horizontal, 2)
            .padding(.vertical, sharpened ? 1 : 0)
        }
        .frame(height: sharpened ? 30 : 34)
    }

    private func todayChip(_ attachment: Attachment) -> some View {
        HStack(spacing: 6) {
            Image(icon: AttachmentChip.symbol(for: attachment))
                // Decorative: a glyph in a badge, not text (FR-015).
                .glyph(size: 10)
            VStack(alignment: .leading, spacing: 0) {
                Text(attachment.displayName)
                    .lineLimit(1)
                if let refusal = refusal(attachment) {
                    // Said before it is sent, not after.
                    FieldNote(text: refusal)
                }
            }
            Button {
                remove(attachment)
            } label: {
                Image(icon: "xmark")
                    // Decorative: a glyph in a badge, not text (FR-015).
                    .glyph(size: 8, weight: .bold)
            }
            .paperIconButton(.inField)
            .foregroundStyle(.secondary)
            .help("Remove \(attachment.displayName)")
            .accessibilityLabel("Remove \(attachment.displayName)")
        }
        .appText(.supporting)
        .padding(.horizontal, 10)
        .padding(.vertical, 5)
        .paperPill()
        .help(attachment.displayName)
    }
}

/// One attachment on the approved design (#8582, "Attachment chip"): `well`, a rule,
/// `radius.control`, 28 high; a thumbnail of 20 or an icon of 12, the name cut in the middle,
/// the size in `fine`, and Remove (20 × 20) with a label and a help tag. A refused one has the
/// `line.failure` edge, `circle-x` and the reason. Delete on a focused chip removes it.
struct AttachmentChip: View {
    let attachment: Attachment
    let refusal: String?
    let remove: () -> Void
    @State private var thumbnail: NSImage?
    @FocusState private var focused: Bool

    var body: some View {
        HStack(spacing: 6) {
            lead
            Text(attachment.displayName)
                .appText(.supporting)
                .foregroundStyle(Paper.ink)
                .lineLimit(1)
                .truncationMode(.middle)
                .frame(maxWidth: 180, alignment: .leading)
                .fixedSize(horizontal: true, vertical: false)
            if let refusal {
                // Said before it is sent, not after: the reason, in the failure's colour.
                Text(refusal)
                    .appText(.fine)
                    .foregroundStyle(StateTint.failure.style(or: .primary))
                    .lineLimit(1)
                    .truncationMode(.tail)
                    .frame(maxWidth: 220, alignment: .leading)
                    .fixedSize(horizontal: true, vertical: false)
            } else if let size = Self.size(of: attachment) {
                Text(size)
                    .appText(.fine)
                    .monospacedDigit()
                    .foregroundStyle(Paper.tertiary)
                    .fixedSize()
            }
            Button(action: remove) {
                Image(icon: "xmark")
                    // Decorative: the button has the words (#8582: fixes the audit).
                    .glyph(size: 10, weight: .semibold)
                    .frame(width: 20, height: 20)
                    .contentShape(Rectangle())
            }
            .paperIconButton(.inField)
            .foregroundStyle(Paper.secondary)
            .help("Remove \(attachment.displayName)")
            .accessibilityLabel("Remove \(attachment.displayName)")
        }
        .padding(.leading, 6)
        .padding(.trailing, 4)
        .frame(height: 28)
        .background(Paper.well, in: RoundedRectangle(cornerRadius: Paper.Radius.control))
        .overlay(RoundedRectangle(cornerRadius: Paper.Radius.control)
            .strokeBorder(refusal == nil ? Paper.rule : Paper.lineFailure, lineWidth: 1))
        .overlay {
            if focused {
                RoundedRectangle(cornerRadius: Paper.Radius.control).strokeBorder(Paper.accent, lineWidth: 2)
            }
        }
        .focusable()
        .focusEffectDisabled()
        .focused($focused)
        .onKeyPress(keys: [.delete, .deleteForward]) { _ in
            remove()
            return .handled
        }
        .help(refusal.map { "\(attachment.displayName): \($0)" } ?? attachment.displayName)
        .accessibilityElement(children: .contain)
        .accessibilityLabel(attachment.displayName)
        .task(id: attachment.id) { thumbnail = Self.thumbnail(of: attachment) }
    }

    @ViewBuilder private var lead: some View {
        if refusal != nil {
            Image(icon: "xmark.circle")
                .glyph(size: 12)
                .foregroundStyle(StateTint.failure.style(or: .primary))
                .accessibilityHidden(true)
        } else if let thumbnail {
            Image(nsImage: thumbnail)
                .resizable()
                .aspectRatio(contentMode: .fill)
                .frame(width: 20, height: 20)
                .clipShape(RoundedRectangle(cornerRadius: Paper.Radius.bar))
                .accessibilityHidden(true)
        } else {
            Image(icon: Self.symbol(for: attachment))
                .glyph(size: 12)
                .foregroundStyle(Paper.secondary)
                .accessibilityHidden(true)
        }
    }

    static func symbol(for attachment: Attachment) -> String {
        switch attachment.block {
        case .image: return "photo"
        case .audio: return "waveform"
        case .resource: return "doc.text"
        default: return "doc"
        }
    }

    /// "212 KB", or nil when the size is not known (an owned document).
    static func size(of attachment: Attachment) -> String? {
        guard let bytes = attachment.byteCount else { return nil }
        return ByteCountFormatter.string(fromByteCount: Int64(bytes), countStyle: .file)
    }

    /// A picture sent by value, made small once, not on every draw.
    private static func thumbnail(of attachment: Attachment) -> NSImage? {
        guard case .image(let data, _, _) = attachment.block else { return nil }
        return NSImage(data: data)
    }
}
