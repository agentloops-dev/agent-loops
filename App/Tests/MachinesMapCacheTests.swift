import Foundation
import Testing
@testable import Agents

struct MachinesMapCacheTests {
    @Test func linkBytesUseBinaryUnits() {
        let cases: [(Int64, String)] = [
            (0, "0 B"),
            (1_023, "\(1_023.formatted()) B"),
            (1_024, "1 KiB"),
            (262_144, "256 KiB"),
            (1_048_575, "\(1_023.99.formatted()) KiB"),
            (1_048_576, "1 MiB"),
        ]
        for (count, expected) in cases {
            let metrics = MachinesMapMachine.Metrics(calls: nil, sentBytes: nil, receivedBytes: count, socketObserved: nil)
            #expect(metrics.words == "Calls unavailable · Sent bytes unavailable · Received: \(expected)")
        }
    }

    @Test func optionalMetricsAndFreshness() throws {
        let page = try decode("""
        {
          "asOf": 1000, "revision": "first", "machines": [{
            "id": "worker", "name": "Worker", "state": "online",
            "capacity": "near", "capacityAt": 975, "capacityReasons": ["cpu"],
            "receivedAt": 1000, "reportState": "current", "report": {
              "intervalStart": 980, "intervalEnd": 1000, "elapsedMs": 20000,
              "activity": {"working": 0, "waiting": 1, "buildLeases": 0},
              "traffic": {"calls": "complete", "bytes": "unavailable", "sockets": "partial",
                "destinations": [
                  {"kind": "hostname", "address": "example.com", "calls": 0},
                  {"kind": "ip", "address": "203.0.113.1", "socketObserved": true}
                ], "truncated": false}
            }
          }]
        }
        """)
        var cache = MachinesMapCache()
        cache.replace(with: page)
        var row = try #require(cache.rows.first)
        #expect(row.workWords.contains("Working: 0"))
        #expect(row.workWords.contains("Active tool calls unavailable"))
        let destinations = try #require(row.report?.traffic?.destinations)
        #expect(destinations[0].metrics.calls == 0)
        #expect(destinations[0].metrics.byteTotal == nil)
        #expect(destinations[1].metrics.socketObserved == true)
        #expect(destinations[1].metrics.calls == nil)
        #expect(row.trafficWords.contains("Partial coverage"))

        cache.expire(at: Date(timeIntervalSinceReferenceDate: 1045))
        row = try #require(cache.rows.first)
        #expect(row.reportState == .stale)
        #expect(row.report != nil)

        cache.expire(at: Date(timeIntervalSinceReferenceDate: 1095))
        row = try #require(cache.rows.first)
        #expect(row.capacity == nil)
        #expect(row.report != nil)

        cache.expire(at: Date(timeIntervalSinceReferenceDate: 1120))
        row = try #require(cache.rows.first)
        #expect(row.reportState == .expired)
        #expect(row.report == nil)

        cache.replace(with: try decode(#"{"asOf":1121,"revision":"first","unchanged":true}"#))
        #expect(cache.rows.first?.report == nil)
        #expect(cache.readAt == Date(timeIntervalSinceReferenceDate: 1121))
    }

    @Test func disconnectClearsLiveMetricsAndAnOlderReadCannotRestoreThem() throws {
        let page = try decode("""
        {"asOf":1000,"revision":"first","machines":[
          {"id":"worker","name":"Worker","state":"online","reportState":"current",
           "receivedAt":1000,"capacity":"ok","capacityAt":1000,
           "report":{"intervalStart":980,"intervalEnd":1000,"elapsedMs":20000}}
        ]}
        """)
        var cache = MachinesMapCache()
        cache.replace(with: page)
        let id = try #require(cache.rows.first?.id)
        let seen = Date(timeIntervalSinceReferenceDate: 1002)
        cache.disconnect(id, at: seen)
        let row = try #require(cache.rows.first)
        #expect(!row.isOnline)
        #expect(row.lastSeen == seen)
        #expect(row.report == nil)
        #expect(row.capacity == nil)

        cache.replace(with: try decode(#"{"asOf":1003,"revision":"next"}"#))
        cache.replace(with: page)
        #expect(cache.rows.isEmpty)
    }

    @Test func pagedRowsKeepOrderAndReplaceValuesByID() throws {
        var cache = MachinesMapCache()
        cache.replace(with: try decode("""
        {"asOf":1000,"revision":"first","nextMachineCursor":"page2","machines":[
          {"id":"worker","name":"Worker","state":"online","reportState":"waiting"}
        ]}
        """))
        cache.append(try decode("""
        {"asOf":1001,"revision":"page2","machines":[
          {"id":"worker","name":"Worker","state":"online","reportState":"unavailable"},
          {"id":"spare","name":"Spare","state":"online","reportState":"unsupported"}
        ]}
        """), machines: true, clients: false)
        #expect(cache.rows.map(\.name) == ["Worker", "Spare"])
        #expect(cache.rows.map(\.trafficWords) == ["Traffic unavailable", "Traffic reports unsupported"])
        #expect(cache.nextMachineCursor == nil)
        #expect(cache.machinePages == 2)
    }

    private func decode(_ json: String) throws -> MachinesMapPage {
        try JSONDecoder().decode(MachinesMapPage.self, from: Data(json.utf8))
    }
}
