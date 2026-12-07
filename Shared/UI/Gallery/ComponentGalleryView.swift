#if DEBUG
import SwiftUI

/// The component gallery's page (#8629): each component of `design/components.json`, and under
/// it each state, light beside dark (one above the other on a narrow screen), at the size the
/// snapshot tests draw it. Window ▸ Component Gallery on the Mac and Settings ▸ Component
/// Gallery on the Remote, in a Debug build only.
struct ComponentGalleryView: View {
    @State private var entries = ComponentGallery.entries

    var body: some View {
        ScrollView([.vertical, .horizontal]) {
            LazyVStack(alignment: .leading, spacing: Paper.Space.xl) {
                ForEach(components, id: \.self) { component in
                    VStack(alignment: .leading, spacing: Paper.Space.m) {
                        Text(component).appText(.title).fontWeight(.semibold)
                            .accessibilityAddTraits(.isHeader)
                        ForEach(entries.filter { $0.component == component }) { entry in
                            GalleryEntryRow(entry: entry)
                        }
                    }
                }
            }
            .padding(Paper.Space.xl)
        }
        .paperGround()
        .navigationTitle(ComponentGallery.title)
    }

    /// The components, in the order of their first entry.
    private var components: [String] {
        var seen = Set<String>()
        return entries.map(\.component).filter { seen.insert($0).inserted }
    }
}

/// One state: its name, then the light and dark pictures, or why the gallery has none.
private struct GalleryEntryRow: View {
    let entry: GalleryEntry
    #if os(iOS)
    @Environment(\.horizontalSizeClass) private var sizeClass
    #endif

    var body: some View {
        VStack(alignment: .leading, spacing: Paper.Space.xs) {
            Text(entry.state).appText(.supporting).foregroundStyle(Paper.secondary)
            if let why = entry.notDrawn {
                Text(why).appText(.fine).foregroundStyle(Paper.tertiary)
            }
            if entry.hasView {
                lay { looks(sharpened: false) }
            }
            #if os(macOS)
            // The sharpened look is the Mac's, behind `paper-sharpened` (#8720).
            if entry.sharpened != nil {
                Text("Sharpened (paper-sharpened)").appText(.fine).foregroundStyle(Paper.tertiary)
                lay { looks(sharpened: true) }
            }
            #endif
        }
    }

    @ViewBuilder private func lay(@ViewBuilder _ content: () -> some View) -> some View {
        if isNarrow {
            VStack(alignment: .leading, spacing: Paper.Space.s) { content() }
        } else {
            HStack(alignment: .top, spacing: Paper.Space.l) { content() }
        }
    }

    private var isNarrow: Bool {
        #if os(iOS)
        sizeClass == .compact
        #else
        false
        #endif
    }

    @ViewBuilder private func looks(sharpened: Bool) -> some View {
        ForEach(GalleryLook.allCases) { look in
            GalleryFrame(entry: entry, look: look, sharpened: sharpened)
                .overlay { RoundedRectangle(cornerRadius: Paper.Radius.code).strokeBorder(Paper.rule) }
        }
    }
}

/// An entry as the snapshot tests draw it: its fixed size, on the ground, in one look.
/// `sharpened` draws its sharpened picture (#8720); either way the flag itself is not read,
/// so a picture is the same whatever this Mac's `paper-sharpened` is.
struct GalleryFrame: View {
    let entry: GalleryEntry
    let look: GalleryLook
    var sharpened = false

    var body: some View {
        let sharp = sharpened ? entry.sharpened : nil
        (sharp?.view ?? entry.view)
            .padding(Paper.Space.m)
            .frame(width: sharp?.width ?? entry.width, height: sharp?.height ?? entry.height, alignment: .topLeading)
            .background(Paper.ground)
            .environment(\.paperSharpenedOverride, sharpened)
            .environment(\.colorScheme, look.scheme)
            .clipped()
    }
}
#endif
