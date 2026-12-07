#if DEBUG
import SwiftUI

/// The component gallery's page (#8629): each component of `design/components.json`, and under
/// it each state, light beside dark (one above the other on a narrow screen), at the size the
/// snapshot tests draw it. Window ▸ Component Gallery on the Mac and Settings ▸ Component
/// Gallery on the Remote, in a Debug build only.
struct ComponentGalleryView: View {
    @State private var entries = ComponentGallery.entries
    /// Shows the redesign's sharpened look (flag `paper-sharpened`, epic #8718) whatever the
    /// flag says, so both looks can be seen side by side in time. The snapshot tests draw today's.
    @State private var sharpened = false

    var body: some View {
        ScrollView([.vertical, .horizontal]) {
            LazyVStack(alignment: .leading, spacing: Paper.Space.xl) {
                Toggle("Paper, sharpened (#8718)", isOn: $sharpened)
                    .toggleStyle(.switch)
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
            .environment(\.paperSharpenedShown, sharpened)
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
            if !entry.hasView {
                EmptyView()
            } else if isNarrow {
                VStack(alignment: .leading, spacing: Paper.Space.s) { looks }
            } else {
                HStack(alignment: .top, spacing: Paper.Space.l) { looks }
            }
        }
    }

    private var isNarrow: Bool {
        #if os(iOS)
        sizeClass == .compact
        #else
        false
        #endif
    }

    @ViewBuilder private var looks: some View {
        ForEach(GalleryLook.allCases) { look in
            GalleryFrame(entry: entry, look: look)
                .overlay { RoundedRectangle(cornerRadius: Paper.Radius.code).strokeBorder(Paper.rule) }
        }
    }
}

/// An entry as the snapshot tests draw it: its fixed size, on the ground, in one look.
struct GalleryFrame: View {
    let entry: GalleryEntry
    let look: GalleryLook
    /// The sharpened look when the gallery's switch is on; else today's, whatever the flag.
    @Environment(\.paperSharpenedShown) private var sharpened

    var body: some View {
        entry.view
            .environment(\.paperSharpenedShown, sharpened ?? false)
            .padding(Paper.Space.m)
            .frame(width: entry.width, height: entry.height, alignment: .topLeading)
            .background(Paper.ground)
            .environment(\.colorScheme, look.scheme)
            .clipped()
    }
}
#endif
