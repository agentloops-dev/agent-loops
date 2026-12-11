import AgentsKitCore
import Foundation
import Observation
import Synchronization
import Testing
@testable import Agents

/// The machine page's 3 s read redraws only what shows a value that moved (#9463; findings 4
/// and 16 of #8769). Made-up machines only.
@Suite("Machine page usage read")
@MainActor
struct MachineUsageReadTests {
    private func usage(cpu: Double, free: Int64) -> DaemonAPI.MachineUsageState {
        let reading = DiskReading(volume: "Data", mount: "/", freeBytes: free, totalBytes: 1_000_000_000_000)
        return DaemonAPI.MachineUsageState(
            machine: DaemonAPI.MachineUsage(cpuPercent: cpu, cpuCount: 8, memoryUsed: 8, memoryTotal: 16),
            disks: [DiskAlarm(reading: reading, level: free < 50_000_000_000 ? .low : .ok, threshold: 50_000_000_000)])
    }

    private func moves(_ read: @escaping () -> Void, after change: () -> Void) -> Bool {
        let moved = Mutex(false)
        withObservationTracking { read() } onChange: { moved.withLock { $0 = true } }
        change()
        return moved.withLock { $0 }
    }

    @Test("A read that moves only the CPU leaves the page body, the disks and the headline alone")
    func cpuMovesOnlyTheTiles() {
        let reader = MachineUsageRead()
        reader.took(usage(cpu: 10, free: 400_000_000_000), folders: [])
        #expect(reader.hasUsage)
        #expect(reader.headline?.reading.mount == "/")

        let next = usage(cpu: 30, free: 400_000_000_000)
        #expect(!moves({ _ = reader.hasUsage; _ = reader.disks; _ = reader.headline }) {
            reader.took(next, folders: [])
        })
        #expect(moves({ _ = reader.machine }) { reader.took(usage(cpu: 40, free: 400_000_000_000), folders: []) })
    }

    @Test("A failed read keeps the last values and says why once")
    func failureKeepsValues() {
        let reader = MachineUsageRead()
        reader.took(usage(cpu: 10, free: 400_000_000_000), folders: [])
        reader.failed("box-1 cannot be asked now")
        #expect(reader.machine?.cpuPercent == 10)
        #expect(!moves({ _ = reader.failure }) { reader.failed("box-1 cannot be asked now") })
        reader.reset()
        #expect(!reader.hasUsage && reader.disks == nil && reader.readAt == nil)
    }
}
