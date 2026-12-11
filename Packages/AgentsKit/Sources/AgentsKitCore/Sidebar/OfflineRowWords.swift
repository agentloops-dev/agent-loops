import Foundation

/// How a row says that its machine does not answer (#8620, #9236): words and `cloud-off`,
/// never faded and never red. What the row shows is the last it heard, and the words say so.
public enum OfflineRowWords {
    /// `cloud-off` (`icloud.slash` maps to it in `LucideIcons`).
    public static let icon = "icloud.slash"

    /// "build-01 offline": in the row's time place while its machine does not answer.
    public static func time(machine: String) -> String { "\(machine) offline" }

    /// What VoiceOver adds to the row: "machine build-01 offline".
    public static func spoken(machine: String) -> String { "machine \(machine) offline" }

    /// The lead and the line of a machine's own row while it is offline, or nil while it
    /// answers: `cloud-off` in place of the machine's icon, never a red one.
    public static func machineRow(_ status: MachineSetupWords.Status) -> (icon: String, words: String)? {
        status.kind == .offline ? (icon, status.text) : nil
    }
}
