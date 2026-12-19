import AgentsKitCore
import Foundation

struct MachinesMapQuery: Encodable {
    struct Filters: Encodable, Hashable {
        let project: String?
        let state: String?
    }

    let filters: Filters
    var machineCursor: String?
    var clientCursor: String?
    var ifRevision: String?
}

struct MachinesMapPage: Decodable {
    struct Control: Decodable {
        let name: String
        let state: String
    }

    let asOf: Date
    let revision: String
    let unchanged: Bool?
    let control: Control?
    let machines: [MachinesMapMachine]?
    let clients: [ClientRecord]?
    let nextMachineCursor: String?
    let nextClientCursor: String?
}

struct MachinesMapMachine: Decodable, Identifiable {
    enum ReportState: String, Decodable {
        case current, stale, expired, waiting, unsupported, offline, cacheLimit, unavailable
    }

    struct Report: Decodable {
        struct Activity: Decodable {
            let working: Int?
            let waiting: Int?
            let activeTools: Int?
            let buildLeases: Int?
        }

        let intervalStart: Date
        let intervalEnd: Date
        let elapsedMs: Int
        let activity: Activity?
        let traffic: Traffic?
    }

    struct Traffic: Decodable {
        let calls: String
        let bytes: String
        let sockets: String
        let destinations: [Destination]
        let other: Metrics?
        let truncated: Bool

        var coverage: [String] { [calls, bytes, sockets] }
    }

    struct Destination: Decodable, Identifiable {
        let kind: String
        let address: String
        let metrics: Metrics

        var id: String { kind + ":" + address }

        init(from decoder: any Decoder) throws {
            let fields = try decoder.container(keyedBy: CodingKeys.self)
            kind = try fields.decode(String.self, forKey: .kind)
            address = try fields.decode(String.self, forKey: .address)
            metrics = try Metrics(from: decoder)
        }

        private enum CodingKeys: CodingKey { case kind, address }
    }

    struct Metrics: Decodable {
        let calls: Int64?
        let sentBytes: Int64?
        let receivedBytes: Int64?
        let socketObserved: Bool?

        var byteTotal: Int64? {
            guard sentBytes != nil || receivedBytes != nil else { return nil }
            return (sentBytes ?? 0) + (receivedBytes ?? 0)
        }

        var words: String {
            var values: [String] = []
            if socketObserved == true { values.append("Peer observed") }
            values.append(calls.map { "Calls: \($0.formatted())" } ?? "Calls unavailable")
            if byteTotal == nil {
                values.append("Bytes unavailable")
            } else {
                values.append(sentBytes.map { "Sent: \(Self.byteCount($0))" } ?? "Sent bytes unavailable")
                values.append(receivedBytes.map { "Received: \(Self.byteCount($0))" } ?? "Received bytes unavailable")
            }
            return values.joined(separator: " · ")
        }

        private static func byteCount(_ count: Int64) -> String {
            let units = ["EiB", "PiB", "TiB", "GiB", "MiB", "KiB"]
            var scale: UInt64 = 1 << 60
            for unit in units {
                if count.magnitude >= scale {
                    let value = Double(count) / Double(scale)
                    let format = FloatingPointFormatStyle<Double>.number
                        .precision(.fractionLength(0...2)).rounded(rule: .towardZero)
                    return "\(value.formatted(format)) \(unit)"
                }
                scale >>= 10
            }
            return "\(count.formatted()) B"
        }
    }

    let id: MachineRef
    let name: String
    let state: String
    var lastSeen: Date?
    var capacity: DaemonAPI.CapacityLevel?
    let capacityAt: Date?
    let capacityReasons: [DaemonAPI.CapacityReason]?
    let receivedAt: Date?
    var report: Report?
    var reportState: ReportState

    var isOnline: Bool { state == "online" && reportState != .offline }

    mutating func expire(at now: Date) {
        guard isOnline else {
            capacity = nil
            report = nil
            return
        }
        if let capacityAt, now.timeIntervalSince(capacityAt) >= 120 { capacity = nil }
        if let receivedAt, report != nil {
            let age = now.timeIntervalSince(receivedAt)
            if age >= 120 {
                reportState = .expired
                report = nil
            } else if age >= 45 {
                reportState = .stale
            }
        }
    }
}

/// A scope's inventory order and live records. Reports are held only in RAM.
struct MachinesMapCache {
    private var machines: [MachineRef: MachinesMapMachine] = [:]
    private var machineIDs: [MachineRef] = []
    private var clients: [UUID: ClientRecord] = [:]
    private var clientIDs: [UUID] = []
    private(set) var control: MachinesMapPage.Control?
    private(set) var readAt: Date?
    private(set) var revision: String?
    private(set) var nextMachineCursor: String?
    private(set) var nextClientCursor: String?
    private(set) var machinePages = 1
    private(set) var clientPages = 1

    var rows: [MachinesMapMachine] { machineIDs.compactMap { machines[$0] } }
    var connectedClients: [ClientRecord] { clientIDs.compactMap { clients[$0] } }

    mutating func replace(with page: MachinesMapPage) {
        guard readAt.map({ $0 <= page.asOf }) ?? true else { return }
        readAt = page.asOf
        guard page.unchanged != true else { return }
        self = Self(readAt: page.asOf, revision: page.revision)
        control = page.control
        append(page, machines: true, clients: true)
        machinePages = 1
        clientPages = 1
    }

    mutating func append(_ page: MachinesMapPage, machines includesMachines: Bool, clients includesClients: Bool) {
        if includesMachines {
            for row in page.machines ?? [] {
                if machines.updateValue(row, forKey: row.id) == nil { machineIDs.append(row.id) }
            }
            nextMachineCursor = page.nextMachineCursor
            machinePages += 1
        }
        if includesClients {
            for client in page.clients ?? [] {
                if clients.updateValue(client, forKey: client.id) == nil { clientIDs.append(client.id) }
            }
            nextClientCursor = page.nextClientCursor
            clientPages += 1
        }
    }

    mutating func expire(at now: Date) {
        for id in machineIDs {
            guard var row = machines[id] else { continue }
            let hadReport = row.report != nil
            let previousState = row.reportState
            let previousCapacity = row.capacity
            row.expire(at: now)
            if hadReport != (row.report != nil) || previousState != row.reportState || previousCapacity != row.capacity {
                machines[id] = row
            }
        }
    }

    mutating func disconnect(_ id: MachineRef, at now: Date) {
        guard machines[id]?.isOnline == true else { return }
        machines[id]?.reportState = .offline
        machines[id]?.lastSeen = now
        machines[id]?.expire(at: now)
        revision = nil
    }

    mutating func remove(_ id: MachineRef) {
        machines.removeValue(forKey: id)
        machineIDs.removeAll { $0 == id }
        revision = nil
    }

    init(readAt: Date? = nil, revision: String? = nil) {
        self.readAt = readAt
        self.revision = revision
    }
}
