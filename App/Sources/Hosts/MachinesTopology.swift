import AgentsKitCore
import SwiftUI

extension MachinesMapMachine {
    var capacityWords: String {
        switch capacity {
        case .ok: return "Capacity available"
        case .none: return "Capacity unavailable"
        case .near, .full:
            let level = capacity == .near ? "Near capacity" : "At capacity"
            let signals = (capacityReasons ?? []).map { reason in
                switch reason {
                case .cpu: "CPU load"
                case .memory: "Memory pressure"
                case .disk: "Disk pressure"
                }
            }
            return ([level] + signals).joined(separator: " · ")
        }
    }

    var workWords: String {
        guard let activity = report?.activity else { return "Work unavailable" }
        let gauges: [(String, Int?)] = [
            ("Working", activity.working), ("Waiting", activity.waiting),
            ("Active tool calls", activity.activeTools), ("Build leases", activity.buildLeases)
        ]
        let words = gauges.map { label, value in
            value.map { "\(label): \($0.formatted())" } ?? "\(label) unavailable"
        }.joined(separator: " · ")
        return reportState == .stale ? "Last reported · " + words : words
    }

    var completedWithoutTraffic: Bool {
        guard let traffic = report?.traffic else { return false }
        return traffic.destinations.isEmpty && !traffic.truncated && traffic.coverage.contains("complete")
    }

    var trafficWords: String {
        let status: String
        switch reportState {
        case .waiting: return "Waiting for first report"
        case .unsupported: return "Traffic reports unsupported"
        case .cacheLimit: return "Report unavailable · Cache limit"
        case .expired: return "Report expired"
        case .offline: return "Offline"
        case .unavailable: return "Traffic unavailable"
        case .current: status = "Current"
        case .stale: status = "Stale"
        }
        guard let traffic = report?.traffic else { return "Traffic unavailable" }
        let count = traffic.destinations.count
        var words = [status]
        if count > 0 {
            words.append(count == 1 ? "1 destination" : "\(count) destinations")
        } else if completedWithoutTraffic {
            words.append("No traffic observed")
        } else {
            words.append("Traffic unavailable")
        }
        if traffic.coverage.contains("partial") ||
            (traffic.coverage.contains("unavailable") && traffic.coverage.contains("complete")) {
            words.append("Partial coverage")
        }
        if traffic.truncated { words.append("Destination limit reached") }
        return words.joined(separator: " · ")
    }
}

@MainActor @ViewBuilder
func machineIdentity(_ machine: MachinesMapMachine, open: @escaping (MachineRef) -> Void) -> some View {
    VStack(alignment: .leading, spacing: Paper.Space.xs) {
        Button(machine.name) { open(machine.id) }.paperLink()
        if !machine.isOnline, let lastSeen = machine.lastSeen {
            LastUpdateTimeline(read: lastSeen) { now in
                Text("Offline · Last seen \(LastUpdate.age(since: lastSeen, now: now))")
            }
        } else {
            Text(machine.isOnline ? "Online" : machine.state.capitalized)
        }
    }
}

struct MachinesTopology: View {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private var motionIsReduced: Bool {
        #if DEBUG
        if ControlConfig.walk != nil, ProcessInfo.processInfo.environment["AGENTS_WALK_MACHINES_MAP_REDUCE_MOTION"] == "1" {
            return true
        }
        #endif
        return reduceMotion
    }

    let cache: MachinesMapCache
    let wide: Bool
    let visible: Bool
    let openMachine: (MachineRef) -> Void
    let showList: () -> Void
    let moreClients: () -> Void
    let updating: Bool

    private enum Node: Hashable {
        case client(UUID), control, machine(MachineRef), destination(MachineRef, String)
    }

    private struct Bounds: PreferenceKey {
        static let defaultValue: [Node: Anchor<CGRect>] = [:]
        static func reduce(value: inout [Node: Anchor<CGRect>], nextValue: () -> [Node: Anchor<CGRect>]) {
            value.merge(nextValue(), uniquingKeysWith: { _, new in new })
        }
    }

    private struct Route: Identifiable {
        let machine: MachinesMapMachine
        let destination: MachinesMapMachine.Destination
        var id: Node { .destination(machine.id, destination.id) }
    }

    private enum Stroke: CaseIterable {
        case connection, bytes, calls, peer

        var words: String {
            switch self {
            case .connection: "Connection"
            case .bytes: "Measured bytes"
            case .calls: "Measured calls"
            case .peer: "Peer only"
            }
        }

        var color: Color { self == .bytes || self == .calls ? Paper.chart1 : Paper.edge }

        func style(_ width: CGFloat) -> StrokeStyle {
            let dash: [CGFloat] = switch self {
            case .calls: [6, 3]
            case .peer: [1, 4]
            default: []
            }
            return StrokeStyle(lineWidth: width, lineCap: .round, dash: dash)
        }
    }

    private var machines: [MachinesMapMachine] { Array(cache.rows.prefix(5)) }
    private var routes: [Route] {
        machines.flatMap { machine in
            (machine.report?.traffic?.destinations ?? []).map { Route(machine: machine, destination: $0) }
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: Paper.Space.m) {
            let layout = wide ? AnyLayout(HStackLayout(alignment: .top, spacing: Paper.Space.xxl))
                              : AnyLayout(VStackLayout(alignment: .leading, spacing: Paper.Space.l))
            layout {
                clientsColumn
                controlColumn
                machinesColumn
                destinationColumn
            }
            .padding(Paper.Space.m)
            .paperWell(in: RoundedRectangle(cornerRadius: Paper.Radius.card))
            .overlayPreferenceValue(Bounds.self) { anchors in
                if wide { links(anchors).allowsHitTesting(false).accessibilityHidden(true) }
            }
            if wide {
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: Paper.Space.l) { legend }
                    VStack(alignment: .leading, spacing: Paper.Space.s) { legend }
                }
            }
            if cache.rows.count > machines.count || cache.nextMachineCursor != nil {
                HStack {
                    Text("Showing \(machines.count) of \(cache.rows.count) loaded machines.")
                    Button("Open List", action: showList).paperLink()
                }
            }
        }
        .appText(.fine)
    }

    private var legend: some View {
        ForEach(Stroke.allCases, id: \.self) { stroke in
            HStack {
                Canvas { context, size in
                    let line = Path { path in
                        path.move(to: CGPoint(x: 1, y: size.height / 2))
                        path.addLine(to: CGPoint(x: size.width - 1, y: size.height / 2))
                    }
                    context.stroke(line, with: .color(stroke.color), style: stroke.style(stroke == .bytes ? 4 : 2))
                }
                .frame(width: 20, height: 8)
                .accessibilityHidden(true)
                Text(stroke.words)
            }
        }
    }

    private var clientsColumn: some View {
        column("Clients") {
            ForEach(cache.connectedClients) { client in
                node(.client(client.id)) {
                    Text(client.name).bold()
                    Text("Connected to control plane")
                }
            }
            if cache.nextClientCursor != nil {
                Button("Show More Clients", action: moreClients)
                    .buttonStyle(.paper)
                    .disabled(updating)
            }
        }
    }

    private var controlColumn: some View {
        column("Control plane") {
            if let control = cache.control {
                node(.control) {
                    Text(control.name.isEmpty ? "Control plane" : control.name).bold()
                    Text(control.state == "online" ? "Connected" : control.state.capitalized)
                }
            }
        }
    }

    private var machinesColumn: some View {
        column("Machines") {
            ForEach(machines) { machine in
                node(.machine(machine.id)) {
                    machineIdentity(machine, open: openMachine)
                    if machine.isOnline {
                        Text(machine.capacityWords).bold()
                        Text(machine.workWords)
                        Text(machine.trafficWords)
                    }
                }
            }
        }
    }

    private var destinationColumn: some View {
        column("Observed destinations") {
            if routes.isEmpty, machines.contains(where: \.completedWithoutTraffic) {
                Text("No traffic observed")
                    .foregroundStyle(Paper.secondary)
            }
            ForEach(routes) { route in
                node(route.id) {
                    Text(route.destination.address).bold()
                    Text(route.machine.name)
                    if let report = route.machine.report {
                        Text(interval(report))
                    }
                    if route.machine.reportState == .stale { Text("Stale").bold() }
                    Text(route.destination.metrics.words)
                }
            }
            ForEach(machines) { machine in
                if let traffic = machine.report?.traffic, traffic.truncated {
                    VStack(alignment: .leading, spacing: Paper.Space.xs) {
                        Text("Other destinations").bold()
                        Text(machine.name)
                        if let report = machine.report { Text(interval(report)) }
                        if machine.reportState == .stale { Text("Stale").bold() }
                        if let other = traffic.other { Text(other.words) }
                    }
                }
            }
        }
    }

    private func interval(_ report: MachinesMapMachine.Report) -> String {
        var format = Date.FormatStyle().hour().minute().second()
        format.timeZone = TimeZone(secondsFromGMT: 0) ?? .current
        return "\(report.intervalStart.formatted(format))–\(report.intervalEnd.formatted(format)) UTC"
    }

    private func column<Content: View>(_ title: LocalizedStringKey, @ViewBuilder content: () -> Content) -> some View {
        VStack(alignment: .leading, spacing: Paper.Space.s) {
            Text(title).bold().accessibilityAddTraits(.isHeader)
            content()
        }
        .frame(maxWidth: .infinity, alignment: .topLeading)
    }

    private func node<Content: View>(_ id: Node, @ViewBuilder content: () -> Content) -> some View {
        let shape = RoundedRectangle(cornerRadius: Paper.Radius.row)
        return VStack(alignment: .leading, spacing: Paper.Space.xs, content: content)
            .fixedSize(horizontal: false, vertical: true)
            .padding(Paper.Space.s)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Paper.raised, in: shape)
            .overlay(shape.strokeBorder(Paper.rule))
            .anchorPreference(key: Bounds.self, value: .bounds) { [id: $0] }
    }

    private func links(_ anchors: [Node: Anchor<CGRect>]) -> some View {
        let routes = routes
        let maxBytes = max(1, routes.compactMap { $0.destination.metrics.byteTotal }.max() ?? 1)
        let maxCalls = max(1, routes.compactMap { $0.destination.metrics.calls }.max() ?? 1)
        let pulse = visible && !motionIsReduced && routes.contains {
            let metrics = $0.destination.metrics
            return $0.machine.reportState == .current && ((metrics.byteTotal ?? metrics.calls ?? 0) > 0)
        }
        return GeometryReader { geometry in
            TimelineView(.animation(minimumInterval: 1.0 / 24, paused: !pulse)) { time in
                Canvas { context, _ in
                    func ends(_ from: Node, _ to: Node) -> (CGPoint, CGPoint)? {
                        guard let from = anchors[from], let to = anchors[to] else { return nil }
                        let a = geometry[from], b = geometry[to]
                        return (CGPoint(x: a.maxX, y: a.midY), CGPoint(x: b.minX, y: b.midY))
                    }
                    for client in cache.connectedClients {
                        if let (a, b) = ends(.client(client.id), .control) {
                            draw(.connection, from: a, to: b, width: 1, in: context)
                        }
                    }
                    for machine in machines where machine.isOnline {
                        if let (a, b) = ends(.control, .machine(machine.id)) {
                            draw(.connection, from: a, to: b, width: 1, in: context)
                        }
                    }
                    for route in routes {
                        guard let (a, b) = ends(.machine(route.machine.id), route.id) else { continue }
                        let metrics = route.destination.metrics
                        let stroke: Stroke
                        let width: CGFloat
                        if let bytes = metrics.byteTotal {
                            stroke = .bytes
                            width = 2 + 3 * sqrt(CGFloat(bytes) / CGFloat(maxBytes))
                        } else if let calls = metrics.calls {
                            stroke = .calls
                            width = 2 + 2 * sqrt(CGFloat(calls) / CGFloat(maxCalls))
                        } else {
                            guard metrics.socketObserved == true else { continue }
                            stroke = .peer
                            width = 2
                        }
                        draw(stroke, from: a, to: b, width: width, in: context)
                        if pulse, route.machine.reportState == .current {
                            let phase = CGFloat(time.date.timeIntervalSinceReferenceDate.truncatingRemainder(dividingBy: 3) / 3)
                            if stroke == .bytes {
                                if (metrics.sentBytes ?? 0) > 0 { dot(from: a, to: b, phase: phase, in: context) }
                                if (metrics.receivedBytes ?? 0) > 0 { dot(from: b, to: a, phase: phase, in: context) }
                            } else if stroke == .calls, (metrics.calls ?? 0) > 0 {
                                draw(stroke, from: a, to: b, width: width + 1 + sin(phase * 2 * .pi), in: context)
                            }
                        }
                    }
                }
            }
        }
    }

    private func draw(_ stroke: Stroke, from a: CGPoint, to b: CGPoint, width: CGFloat, in context: GraphicsContext) {
        let mid = (a.x + b.x) / 2
        let path = Path {
            $0.move(to: a)
            $0.addCurve(to: b, control1: CGPoint(x: mid, y: a.y), control2: CGPoint(x: mid, y: b.y))
        }
        context.stroke(path, with: .color(stroke.color), style: stroke.style(width))
    }

    private func dot(from a: CGPoint, to b: CGPoint, phase: CGFloat, in context: GraphicsContext) {
        let mid = (a.x + b.x) / 2
        let rest = 1 - phase
        let x = rest * rest * rest * a.x + 3 * rest * phase * mid + phase * phase * phase * b.x
        let blend = phase * phase * (3 - 2 * phase)
        let y = a.y + blend * (b.y - a.y)
        context.fill(Path(ellipseIn: CGRect(x: x - 3, y: y - 3, width: 6, height: 6)), with: .color(Paper.accent))
    }
}
