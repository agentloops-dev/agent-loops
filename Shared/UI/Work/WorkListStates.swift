import AgentsKitCore
import SwiftUI

/// A Work list's empty, loading and error states (#4391, parts.md section 7).

/// The first read: placeholder rows, a grey circle and two grey bars each, with no spinner in the middle.
struct WorkPlaceholderRows: View {
    var count = WorkLook.placeholderRows

    var body: some View {
        ForEach(0 ..< count, id: \.self) { i in
            HStack(alignment: .top, spacing: 8) {
                Circle().frame(width: 14, height: 14).padding(.top, 2)
                VStack(alignment: .leading, spacing: 6) {
                    RoundedRectangle(cornerRadius: Paper.Radius.code).frame(height: 11).frame(maxWidth: i.isMultiple(of: 2) ? 360 : 280)
                    RoundedRectangle(cornerRadius: Paper.Radius.code).frame(width: 180, height: 9)
                }
            }
            .foregroundStyle(Paper.wash)
            .padding(.vertical, 5)
            .redacted(reason: .placeholder)
            .modifier(WorkShimmer())
            .accessibilityHidden(true)
        }
    }
}

/// A slow shimmer over the placeholders.
struct WorkShimmer: ViewModifier {
    @State private var dim = false

    func body(content: Content) -> some View {
        content
            .opacity(dim ? 0.55 : 1)
            .animation(.easeInOut(duration: 1.1).repeatForever(autoreverses: true), value: dim)
            .onAppear { dim = true }
    }
}

/// An empty page in the middle (#8767, design-system.md "States on every page"): the page's icon of 28, the title
/// ("No open issues"), one line under it in the project's words, and at most one action (Clear filters, Try Again).
struct WorkEmptyState: View {
    let symbol: String
    let title: String
    var line: String?
    var action: (title: String, run: () -> Void)?

    var body: some View {
        ContentUnavailableView {
            Label {
                Text(title)
            } icon: {
                Image(icon: symbol).glyph(size: 28).foregroundStyle(Paper.secondary)
            }
        } description: {
            line.map { Text($0) }
        } actions: {
            if let action { Button(action.title, action: action.run).buttonStyle(.paper) }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

/// A failed update with the last values kept (#8767): a failure banner that says what failed (the machine where there
/// are several), the age of what stays on screen, and Try Again. The page keeps its rows; the rail has no badge for it.
struct WorkUpdateFailedBanner<Actions: View>: View {
    let title: String
    let lines: [String]
    /// When the values on screen were read; nil when nothing is on screen.
    let read: Date?
    @ViewBuilder let actions: () -> Actions

    var body: some View {
        if let read {
            LastUpdateTimeline(read: read) { now in banner(now: now) }
        } else {
            banner(now: Date())
        }
    }

    private func banner(now: Date) -> some View {
        PaneBanner(tone: .failure, title, detail: WorkLook.failedUpdateDetail(lines, read: read, now: now), actions: actions)
            .paneBannerInset()
    }
}

/// What the forges said when a read failed: a strip above the list (not in place of it), a
/// failure banner (#4737), the forge's words, one line each, and Try again. With `read`, what
/// is shown is an earlier read: "Last update 5 min ago" after the words (#5142).
struct WorkErrorStrip: View {
    let lines: [String]
    var read: Date?
    var retry: (() -> Void)?

    init(lines: [String], read: Date? = nil, retry: (() -> Void)? = nil) {
        self.lines = lines
        self.read = read
        self.retry = retry
    }

    var body: some View {
        // A failure banner (#4737): a read that failed. Not the `forge.waiting` wash, which is
        // for a check that runs.
        if !lines.isEmpty {
            PaneBanner(tone: .failure, announcement: lines.joined(separator: " ")) {
                ForEach(lines, id: \.self) { Text($0).lineLimit(1).truncationMode(.tail).help($0) }
                if let read { LastUpdateText(read: read) }
            } actions: {
                if let retry {
                    Button(WorkLook.tryAgain, action: retry)
                }
            }
        }
    }
}

/// A Work page drawn from this device's copy (#4930) while its machine is asked again: a
/// neutral strip above it, with a spinner, that goes when the machine answers. It says when
/// the copy was read (#5142): "From this device. Reading it again. Last update 5 min ago".
struct WorkFromDeviceStrip: View {
    /// When the copy on screen was read from its host; no strip when nil.
    var read: Date?

    var body: some View {
        if let read {
            LastUpdateTimeline(read: read) { now in
                let line = LastUpdate.banner(WorkLook.fromDevice, read: read, now: now)
                PaneBanner(tone: .neutral, busy: true, announcement: line) {
                    PaneBannerWords(line: line, detail: nil)
                } actions: {
                    EmptyView()
                }
            }
        }
    }
}
