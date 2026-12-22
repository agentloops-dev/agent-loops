import AgentsKitCore
import SwiftUI

/// The history of documents opened in one window (#5481).
@MainActor @Observable
final class DocWindowModel: WorkWindowPages {
    @ObservationIgnored private let bringForward: @MainActor (WorkWindowKey) -> Void
    private(set) var history = LineageHistory<DocsPlace>()

    init(place: DocsPlace, bringForward: @escaping @MainActor (WorkWindowKey) -> Void) {
        self.bringForward = bringForward
        history.go(place)
    }

    var key: WorkWindowKey? { history.current?.ref.map { .doc($0) } }
    var canGoBack: Bool { history.canGoBack }
    var canGoForward: Bool { history.canGoForward }

    func go(_ place: DocsPlace) { take { $0.go(place) } }

    func step(back: Bool) { take { if back { $0.back() } else { $0.forward() } } }

    /// Another window that shows the doc, or the list, comes forward: a page has one window at most.
    private func take(_ move: (inout LineageHistory<DocsPlace>) -> Void) {
        var next = history
        move(&next)
        guard let ref = next.current?.ref else { return }
        let key = WorkWindowKey.doc(ref)
        if key != self.key, OpenWorkWindows.shows(key, besides: self) { return bringForward(key) }
        history = next
    }
}

/// A document in its own window (#5481).
struct DocWindow: View {
    @Environment(\.openWindow) private var openWindow
    /// The doc, as the window was opened with it and is restored with it; a link in the window changes it.
    @Binding var key: WorkWindowKey?
    /// The window's model, for the menus of the app; nil once the window closes.
    let opened: ((any WorkWindowPages)?) -> Void
    @State private var model: DocWindowModel?

    var body: some View {
        Group {
            if let model, let place = model.history.current, let ref = place.ref {
                DocPage(ref: ref, line: place.line, window: model).id(place)
                    .toolbar { WorkWindowHistoryButtons(pages: model) }
            } else {
                Color.clear
            }
        }
        .modifier(WorkWindows())
        .task(id: key) { follow() }
        .onChange(of: model?.key) { _, shown in
            if let shown, shown != key { key = shown }
        }
        .onDisappear { close() }
    }

    private func follow() {
        guard let key, let ref = key.docRef, model?.key != key else { return }
        close()
        let made = DocWindowModel(place: DocsPlace(ref: ref)) { [openWindow] in
            openWindow(id: OpenWorkWindow.sceneID, value: $0)
        }
        OpenWorkWindows.opened(made)
        model = made
        opened(made)
    }

    private func close() {
        if let model { OpenWorkWindows.closed(model) }
        model = nil
        opened(nil)
    }
}
