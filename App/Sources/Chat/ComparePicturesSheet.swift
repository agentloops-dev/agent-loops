import AgentsKitCore
import AppKit
import SwiftUI

/// Compare Before and After (#9654): two of a session's pictures side by side, Before on the
/// left and After on the right, each with a menu of the session's pictures to choose from.
///
/// Opened from a picture in the chat, which is the After; the Before is the picture just
/// before it. The pictures are the chat's own bytes, so this shows nothing the chat does not.
/// The web page's `ComparePictures` is the same view.
struct ComparePicturesSheet: View {
    let pictures: [SessionPicture]
    @State private var before: SessionPicture?
    @State private var after: SessionPicture?
    @Environment(\.dismiss) private var dismiss

    init(pictures: [SessionPicture], after: Data) {
        self.pictures = pictures
        let chosen = pictures.first { $0.data == after } ?? pictures.last
        _after = State(initialValue: chosen)
        _before = State(initialValue: chosen.flatMap { SessionPictures.before($0, in: pictures) })
    }

    var body: some View {
        PaperSheet(title: "Compare Before and After", size: .wide) {
            if pictures.count < 2 {
                Text("This chat has one picture only. Attach or ask for another, then compare them.")
                    .appText(.reading)
                    .foregroundStyle(Paper.secondary)
            } else {
                HStack(alignment: .top, spacing: Paper.Space.l) {
                    side("Before", $before)
                    side("After", $after)
                }
            }
        } actions: {
            if pictures.count > 1 {
                Button("Swap") { (before, after) = (after, before) }
                    .help("Put the After on the left and the Before on the right")
            }
            Button("Done") { dismiss() }
                .buttonStyle(.paperProminent)
                .keyboardShortcut(.defaultAction)
        } link: {
            EmptyView()
        }
        .frame(width: Paper.SheetWidth.settings)
        .paperSheet()
    }

    /// One side: its label, the picture, and the menu that chooses it.
    private func side(_ label: String, _ picture: Binding<SessionPicture?>) -> some View {
        VStack(alignment: .leading, spacing: Paper.Space.s) {
            HStack(spacing: Paper.Space.s) {
                Text(label)
                    .appText(.reading)
                    .fontWeight(.semibold)
                Spacer(minLength: 0)
                Picker(label, selection: picture) {
                    ForEach(pictures) { Text($0.name).tag(Optional($0)) }
                }
                .labelsHidden()
                .fixedSize()
            }
            Group {
                if let picture = picture.wrappedValue, let image = NSImage(data: picture.data) {
                    Image(nsImage: image)
                        .resizable()
                        .scaledToFit()
                        .accessibilityLabel("\(label): \(picture.name)")
                } else {
                    Text("This picture cannot be drawn here")
                        .appText(.reading)
                        .foregroundStyle(Paper.secondary)
                }
            }
            .frame(maxWidth: .infinity, minHeight: 240, maxHeight: 520)
            .paperWell(in: RoundedRectangle(cornerRadius: Paper.Radius.card))
        }
        .frame(maxWidth: .infinity)
    }
}
