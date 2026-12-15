import AgentsKitCore
import SwiftUI

// The states of every page (#8775; `docs/reference/design-system.md`, "Pages (Approved,
// #8584, #8587, #8588)"), for Machines, Reports and Status: the first load is the shape of
// what comes, a refresh keeps the rows or bars and says "Updating…", a failed update is
// `ChartReadFailureBanner` (the last values stay, with their age), an offline machine is a
// warning strip, and an empty page is `PageEmpty`. `AgentsKitCore`'s `PageStateWords` says
// their words.

extension EnvironmentValues {
    /// The window is under 860 pt (#8775): stat tiles go 2 across and each allowance's name is
    /// above its meter. A project's window sets it from its own width; nil (a gallery, a
    /// window that does not say) lets a part go by its own width.
    @Entry var windowIsNarrow: Bool?
}

/// What a page's first load shows: the shape of what comes, never an empty state.
enum PageShape {
    /// 6 rows, as a list's.
    case rows
    /// A line of stat tiles.
    case tiles(Int)
    /// The bars of one chart.
    case bars
}

/// A page's first load: the shape of its rows, tiles or bars, with what it reads in words
/// ("Reading 7 of 12 machines…") under it. VoiceOver reads only the words.
struct PageFirstLoad: View {
    let shape: PageShape
    var reading: String?

    init(_ shape: PageShape, reading: String? = nil) {
        self.shape = shape
        self.reading = reading
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Paper.Space.s) {
            Group {
                switch shape {
                case .rows: VStack(alignment: .leading, spacing: 0) { WorkPlaceholderRows(count: PageStateWords.shapeRows) }
                case .tiles(let count): StatTileGrid { ForEach(0 ..< max(count, 1), id: \.self) { _ in tile } }
                case .bars: bars
                }
            }
            .accessibilityHidden(true)
            Text(reading ?? "Loading…")
                .appText(.fine)
                .foregroundStyle(Paper.tertiary)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .accessibilityElement(children: .combine)
    }

    private var tile: some View {
        VStack(alignment: .leading, spacing: Paper.Space.xs) {
            RoundedRectangle(cornerRadius: Paper.Radius.code).frame(width: 70, height: 9)
            RoundedRectangle(cornerRadius: Paper.Radius.code).frame(width: 90, height: 20)
            RoundedRectangle(cornerRadius: Paper.Radius.code).frame(width: 120, height: 9)
        }
        .foregroundStyle(Paper.wash)
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(Paper.Space.m)
        .background(Paper.raised, in: RoundedRectangle(cornerRadius: Paper.Radius.card))
        .overlay(RoundedRectangle(cornerRadius: Paper.Radius.card).strokeBorder(Paper.rule))
        .modifier(WorkShimmer())
    }

    /// Bars of set heights, so the shape does not jump from one draw to the next.
    private var bars: some View {
        HStack(alignment: .bottom, spacing: 2) {
            ForEach(Array([0.45, 0.7, 0.55, 0.9, 0.6, 0.35, 0.75, 0.5, 0.65, 0.4, 0.8, 0.55].enumerated()), id: \.offset) { _, height in
                RoundedRectangle(cornerRadius: Paper.Radius.bar)
                    .frame(maxWidth: .infinity)
                    .frame(height: 140 * height)
            }
        }
        .frame(height: 140, alignment: .bottom)
        .foregroundStyle(Paper.wash)
        .modifier(WorkShimmer())
    }
}

/// A refresh's foot: the rows or bars stay, and this says "Updating…" and how many machines
/// answered ("Reading 7 of 12 machines…").
struct PageUpdating: View {
    /// How many machines answered so far, and of how many; nil when the read is not by machine.
    var machines: (done: Int, total: Int)?

    var body: some View {
        HStack(spacing: Paper.Space.xs) {
            ProgressView().controlSize(.small)
            Text(PageStateWords.updating)
            if let machines {
                Text(PageStateWords.reading(machines.done, of: machines.total)).foregroundStyle(Paper.tertiary)
            }
        }
        .appText(.fine)
        .foregroundStyle(Paper.secondary)
        .accessibilityElement(children: .combine)
    }
}

/// The warning strip of a page with offline machines (#8775): it says what is missing ("Without
/// build-02: it is offline. The chart has 3 of 4 machines."). It is not a failure of the page,
/// so it has no Try Again. It draws nothing when no machine is offline.
struct MissingMachinesStrip: View {
    let offline: [String]
    let total: Int
    var what = "chart"

    var body: some View {
        if let line = PageStateWords.missing(offline: offline, of: total, what: what) {
            PaneBanner(tone: .warning, symbol: "icloud.slash", line)
        }
    }
}

/// An empty page (#8775): an icon of 28, a title, one line in the project's words, and at most
/// one action.
struct PageEmpty<Action: View>: View {
    let title: String
    let icon: String
    let line: String
    let action: Action

    init(_ title: String, icon: String, line: String, @ViewBuilder action: () -> Action) {
        self.title = title
        self.icon = icon
        self.line = line
        self.action = action()
    }

    var body: some View {
        VStack(spacing: Paper.Space.s) {
            Image(icon: icon)
                .glyph(size: PageStateWords.emptyIconSize)
                .foregroundStyle(Paper.tertiary)
                .accessibilityHidden(true)
            Text(title).appText(.reading).fontWeight(.semibold).foregroundStyle(Paper.ink)
                .accessibilityAddTraits(.isHeader)
            Text(line).appText(.supporting).foregroundStyle(Paper.secondary)
                .multilineTextAlignment(.center)
                .frame(maxWidth: 360)
            action.buttonStyle(.paper).padding(.top, Paper.Space.xs)
        }
        .padding(Paper.Space.xl)
        .frame(maxWidth: .infinity, minHeight: 200)
    }
}

extension PageEmpty where Action == EmptyView {
    init(_ title: String, icon: String, line: String) {
        self.init(title, icon: icon, line: line) { EmptyView() }
    }
}
