import AgentsKitCore
import SwiftUI

/// The Fix column of Work ▸ Autopilot (#8278, wireframes v2): next to each reason a row waits for, the
/// action that fixes it. The first is prominent. **Show places** opens a popover with the sessions
/// that use the places; every other fix is the page's to do (`WorkNextPage.act`).
struct FixButtons: View {
    let fixes: [WorkNext.Fix]
    /// The room, for **Show places**.
    var room: DaemonAPI.AutopilotRoom?
    var title: (UUID) -> String? = { _ in nil }
    var openSession: (UUID) -> Void = { _ in }
    /// Draw the first fix prominent.
    var prominent = true
    let act: (WorkNext.Fix) -> Void
    @State private var showsPlaces = false

    var body: some View {
        HStack(spacing: 6) {
            ForEach(Array(fixes.enumerated()), id: \.element) { index, fix in
                if index == 0, prominent {
                    button(fix).buttonStyle(.paperProminent)
                } else {
                    button(fix).buttonStyle(.paper)
                }
            }
        }
        .controlSize(.small)
        .fixedSize()
    }

    @ViewBuilder
    private func button(_ fix: WorkNext.Fix) -> some View {
        if fix == .showPlaces {
            Button(fix.title) { showsPlaces = true }
                .help(fix.help)
                .popover(isPresented: $showsPlaces, arrowEdge: .bottom) {
                    PlacesList(room: room, title: title) { id in
                        showsPlaces = false
                        openSession(id)
                    }
                }
        } else {
            Button(fix.title) { act(fix) }
                .help(fix.help)
        }
    }
}

/// **Show places**: the running sessions that use the folder's places, oldest first. Each opens
/// its chat.
private struct PlacesList: View {
    let room: DaemonAPI.AutopilotRoom?
    let title: (UUID) -> String?
    let open: (UUID) -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text(room.map(WorkNext.placesHead) ?? WorkNext.placesTitle)
                .appText(.supporting).fontWeight(.semibold)
            if let room, !room.places.isEmpty {
                ForEach(room.places, id: \.self) { id in
                    Button { open(id) } label: {
                        Text(title(id) ?? WorkNext.sessionTitle)
                            .lineLimit(1)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .contentShape(Rectangle())
                    }
                    .paperLink()
                    .help("Open the session")
                }
            } else {
                Text(WorkNext.noPlaces).appText(.supporting).foregroundStyle(.secondary)
            }
        }
        .padding(12)
        .frame(minWidth: 240, maxWidth: 360, alignment: .leading)
    }
}

extension WorkNext {
    /// A fix that only opens a place (#8278): a session, a page of Work, a run on the forge,
    /// Project Settings or a machine's page. The ones that write are the page's.
    @MainActor
    static func open(_ fix: Fix, model: any WorkModel, folder: Folder?, openURL: OpenURLAction) {
        let key = folder.map { FolderKey(host: $0.host, folder: $0.url) }
        switch fix {
        case let .goTo(ref): model.showWork(WorkPlace(kind: .issue, ref: ref))
        case .limits: if let key { _ = model.openOutside(.limits(key)) }
        case .turnOn: model.showWork(WorkPlace(kind: .next))
        case .machineUse: _ = model.openOutside(.machine(folder?.host ?? .mac))
        case let .openFixMain(id), let .lastLead(id), let .openLead(id): model.openWorkSession(id)
        case let .openRun(url): openURL(url)
        case .raiseEstimate, .takeOffHold, .showPlaces, .resume: break
        }
    }
}

extension View {
    /// Work ▸ Autopilot's refresh in the toolbar.
    func workRefresh(reading: Bool, refresh: @escaping () -> Void) -> some View {
        toolbar {
            ToolbarItem(placement: .primaryAction) {
                WorkRefreshButton(running: reading, action: refresh)
            }
            .paperToolbarBackground()
        }
    }
}
