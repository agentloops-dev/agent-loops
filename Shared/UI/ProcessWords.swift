import AgentsKitCore
import Foundation

/// The numbers as a machine's processes say them in Settings and Processes… (#3453, #4034).
enum ProcessWords {
    static func cpu(_ percent: Double) -> String { MachinePageWords.cpu(percent) }

    /// Resident memory, in the units Activity Monitor uses (1 GB is 1024 MB).
    static func memory(_ bytes: Int64) -> String { MachinePageWords.memory(bytes) }

    static func machineCPU(_ machine: DaemonAPI.MachineUsage) -> String {
        "\(cpu(machine.cpuPercent)) of \(machine.cpuCount) \(machine.cpuCount == 1 ? "core" : "cores")"
    }

    static func machineMemory(_ machine: DaemonAPI.MachineUsage) -> String {
        "\(memory(machine.memoryUsed)) of \(memory(machine.memoryTotal))"
    }
}
