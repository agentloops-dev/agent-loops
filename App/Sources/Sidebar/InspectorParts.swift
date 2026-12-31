import AgentsKitCore
import AppKit
import SwiftUI

// The parts every pane of the inspector shares on the approved design (#8748, epic #8741): the
// pane's title row, the shape of its rows while it loads, its failed read, and the words of its
// empty states. From the card spec #8582, "7 · The inspector".

/// The words of the inspector's empty states and failed reads (#8582): one place, so the
/// panes say the same things and a test can read them.
enum InspectorWords {
    static let name = "Inspector"
    static let show = "Show Inspector"
    static let hide = "Hide Inspector"

    static let noFolder = "No folder"
    static let folderEmpty = "This folder is empty"
    static let noChanges = "No changes yet"
    static let noTerminal = "No terminal"
    static let newTerminal = "New Terminal"
    static let noPage = "No page open"
    static let nothingExchanged = "Nothing exchanged yet"
    static let nothingInBackground = "Nothing runs in the background"
    static let noPlan = "No plan"
    static let noPlanDetail = "When the agent makes a plan, its steps are listed here."

    static let tryAgain = "Try Again"
    static let previousChange = "Previous Change"
    static let nextChange = "Next Change"

    /// The pane's place in the row, for VoiceOver: "tab 2 of 8".
    static func tab(_ index: Int, of count: Int) -> String { "tab \(index) of \(count)" }
    /// The same with the tab's badge (#9094): "tab 9 of 9, changed".
    static func tab(_ index: Int, of count: Int, badge: String?) -> String {
        badge == nil ? tab(index, of: count) : "\(tab(index, of: count)), changed"
    }
}

/// A pane's title row (#8582): the title in 13 semibold, a count or +N −N after it, and the
/// pane's controls at the right.
struct InspectorTitleRow<Trailing: View>: View {
    let title: String
    var count: String?
    @ViewBuilder var trailing: () -> Trailing

    init(_ title: String, count: String? = nil, @ViewBuilder trailing: @escaping () -> Trailing) {
        self.title = title
        self.count = count
        self.trailing = trailing
    }

    var body: some View {
        HStack(spacing: Paper.Space.s) {
            Text(title)
                .appText(.supporting)
                .fontWeight(.semibold)
                .foregroundStyle(Paper.ink)
                .accessibilityAddTraits(.isHeader)
            if let count {
                Text(count)
                    .appText(.fine)
                    .monospacedDigit()
                    .foregroundStyle(Paper.secondary)
            }
            Spacer(minLength: Paper.Space.s)
            trailing()
        }
        .lineLimit(1)
        .padding(.horizontal, Paper.Space.m)
        .frame(height: Paper.Size.rowHeight)
    }
}

extension InspectorTitleRow where Trailing == EmptyView {
    init(_ title: String, count: String? = nil) {
        self.init(title, count: count) { EmptyView() }
    }
}

/// A pane loading for the first time (#8582, #8615): the shape of its rows, and "Loading…"
/// only after 2 s, so a quick read does not flash words.
struct InspectorLoading: View {
    var rows = 6
    @State private var slow = false

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(0 ..< rows, id: \.self) { i in
                HStack(spacing: 6) {
                    RoundedRectangle(cornerRadius: Paper.Radius.code)
                        .frame(width: 16, height: 16)
                    RoundedRectangle(cornerRadius: Paper.Radius.code)
                        .frame(height: 10)
                        .frame(maxWidth: i.isMultiple(of: 2) ? 180 : 130)
                    Spacer(minLength: 0)
                }
                .padding(.horizontal, Paper.Space.s)
                .frame(height: Paper.Size.rowHeight)
            }
            if slow {
                Text("Loading…")
                    .appText(.fine)
                    .foregroundStyle(Paper.secondary)
                    .padding(Paper.Space.s)
            }
        }
        .foregroundStyle(Paper.wash)
        .modifier(WorkShimmer())
        .padding(.horizontal, Paper.Space.s)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
        .task {
            try? await Task.sleep(for: .seconds(2))
            slow = true
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Loading")
    }
}

/// A failed read (#8582): a `PaneBanner` at the top of the pane with `circle-x`, what failed,
/// why, when the pane last read, and Try Again. The rows from the last read stay under it.
struct InspectorFailed: View {
    let what: String
    var why: String?
    var read: Date?
    let retry: () -> Void

    var body: some View {
        PaneBanner(tone: .failure, symbol: "xmark.circle", what, detail: detail) {
            Button(InspectorWords.tryAgain, action: retry)
        }
        .padding(.horizontal, Paper.Space.s)
        .padding(.top, Paper.Space.s)
    }

    private var detail: String? {
        let parts = [why, read.map { LastUpdate.line(since: $0) }].compactMap { $0 }
        return parts.isEmpty ? nil : parts.joined(separator: " ")
    }
}


/// SwiftUI drawn in an AppKit view of its own, so it sits above the AppKit views under it
/// (#8748). The transcript's words are `NSTextView`s, which draw above anything SwiftUI draws
/// over them, so the inspector over the chat showed a message through it. The environment is
/// passed on whole, objects included, so the content reads it as it would in place.
struct AboveAppKit<Content: View>: NSViewRepresentable {
    let content: Content

    init(@ViewBuilder content: () -> Content) {
        self.content = content()
    }

    func makeNSView(context: Context) -> NSHostingView<AnyView> {
        let host = RaisedHostingView(rootView: AnyView(content.environment(\.self, context.environment)))
        // Sized by the frame SwiftUI gives it, never by its content: no constraints of its own
        // for AppKit to settle in a layout pass (#5947).
        host.sizingOptions = []
        // Keep native subviews inside the same bounds as the SwiftUI content.
        host.clipsToBounds = true
        return host
    }

    func updateNSView(_ host: NSHostingView<AnyView>, context: Context) {
        host.rootView = AnyView(content.environment(\.self, context.environment))
    }
}

/// A hosting view whose layer, and its holders' up to the window's content, composite above
/// their siblings (#8748): the transcript's text views are made after the inspector opens, and
/// SwiftUI adds each new one above the views it already has.
///
/// It stops at a split view's column (#10364). The main window's chat column spans the whole
/// window under the sidebar, so a raised column drew the chat's ground over the sidebar.
///
/// The walk's shot draws it again last (#10745): it draws a clip view's content again over
/// the render, and the chat's clip view is under this one.
final class RaisedHostingView: NSHostingView<AnyView> {
    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        guard let content = window?.contentView else { return }
        var view: NSView? = self
        while let each = view, each !== content, !(each.superview is NSSplitView) {
            each.wantsLayer = true
            each.layer?.zPosition = 1
            view = each.superview
        }
    }
}
