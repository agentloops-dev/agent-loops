import SwiftUI

// The Remote's one empty state, one error banner, one loading state and two title styles (#10367, #10358
// problems 2, 8–11). Every page draws these and none draws its own.

/// An empty page (#10358, problem 10): an icon of 28, a title that says what is not there, one plain sentence that
/// says what the page is for, and at most one action. Centred in the page. Never a fix instruction as the first words.
///
///     RemoteEmptyState(icon: "workflow", title: "No workflows yet",
///                      sentence: "A workflow runs an agent on a schedule or when something happens.",
///                      action: ("New workflow", { … }))
struct RemoteEmptyState: View {
    let icon: String
    let title: String
    var sentence: String?
    var action: (title: String, run: () -> Void)?

    var body: some View {
        VStack(spacing: Paper.Space.s) {
            Image(icon: icon)
                .glyph(size: 28)
                .foregroundStyle(Paper.secondary)
                .accessibilityHidden(true)
            Text(title)
                .appText(.reading)
                .fontWeight(.semibold)
                .foregroundStyle(Paper.ink)
                .multilineTextAlignment(.center)
            if let sentence {
                Text(sentence)
                    .appText(.supporting)
                    .foregroundStyle(Paper.secondary)
                    .multilineTextAlignment(.center)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let action {
                Button(action.title, action: action.run)
                    .buttonStyle(.paper)
                    .padding(.top, Paper.Space.s)
            }
        }
        .padding(Paper.Space.xxxl)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .accessibilityElement(children: .contain)
    }
}

/// The error banner (#10358, problem 10): a warning line that says what failed, a sentence that says why or what
/// still works, and Try Again. It sits in the page's flow above the rows, never over them (problem 7).
struct RemoteErrorBanner: View {
    let title: String
    var sentence: String?
    var retry: (() -> Void)?

    var body: some View {
        PaneBanner(tone: .warning, title, detail: sentence) {
            if let retry { Button("Try Again", action: retry) }
        }
        .padding(.horizontal, Paper.Space.page)
        .padding(.vertical, Paper.Space.s)
    }
}

/// The loading state (#10358, problem 10): the real frame with grey bars, two lines to a row as a session row has,
/// no spinner. One VoiceOver element that says "Loading".
struct RemoteLoadingRows: View {
    var count = 5

    /// The bars' widths, so the rows do not look like one block.
    private static let shares: [CGFloat] = [0.7, 0.5, 0.6, 0.42, 0.66, 0.55]

    var body: some View {
        VStack(spacing: 0) {
            ForEach(0 ..< count, id: \.self) { index in
                let share = Self.shares[index % Self.shares.count]
                HStack(spacing: Paper.Space.s) {
                    VStack(alignment: .leading, spacing: Paper.Space.xs) {
                        bar(height: 10, share: share)
                        bar(height: 8, share: share * 0.6)
                    }
                    Capsule().fill(Paper.wash).frame(width: 44, height: 8)
                }
                .padding(.horizontal, Paper.Space.m)
                .frame(minHeight: Paper.Size.rowHeightTwoLineTouch)
            }
        }
        .modifier(WorkShimmer())
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Loading")
    }

    private func bar(height: CGFloat, share: CGFloat) -> some View {
        GeometryReader { box in
            Capsule().fill(Paper.wash).frame(width: box.size.width * share, height: height)
        }
        .frame(height: height)
    }
}

extension View {
    /// A pushed page's title (#10358, problem 11): inline, centred, and the same on every page. It never changes size
    /// as the list scrolls.
    func remotePageTitle(_ title: String) -> some View {
        navigationTitle(title)
            #if os(iOS)
            .navigationBarTitleDisplayMode(.inline)
            #endif
    }
}

/// The first screen's one large title (#10358, problem 2), drawn in the content, not by the navigation bar, so it
/// does not shrink as the list scrolls. Put it first in the list or the scroll view; give that page an empty inline
/// bar with `remotePageTitle("")`.
struct RemoteLargeTitle: View {
    let title: String

    init(_ title: String) { self.title = title }

    var body: some View {
        Text(title)
            .appText(.title)
            .foregroundStyle(Paper.ink)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, Paper.Space.page)
            .padding(.vertical, Paper.Space.s)
            .accessibilityAddTraits(.isHeader)
    }
}
