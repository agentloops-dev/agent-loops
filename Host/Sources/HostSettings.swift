import AgentsKitCore
import Foundation

/// The role that the person chose for this Mac. The app and its launch agents read
/// the same file in the local host data root.
struct HostSettings: Codable, Sendable, Equatable {
    enum Role: String, Codable, Sendable {
        /// Nothing chosen yet.
        case none
        /// The control plane and this Mac's host, both here.
        case runHere
        /// Only this Mac's host, for a control plane elsewhere (US9).
        case joinElsewhere
    }

    var role: Role = .none
    /// Where the control plane went when it was moved off this Mac (T126, frame T), and
    /// when; and until when this Mac's copy forwards members that haven't heard.
    var movedTo: String?
    var movedAt: Date?
    var forwardingUntil: Date?
    /// Run It Here Again (T127, frames V–Y): this Mac's copy starts empty, to receive the
    /// control plane back; and afterwards, where it came back from and until when that
    /// machine forwards.
    var receiving: Bool?
    var returnedFrom: String?
    var returnForwardingUntil: Date?
    /// Serve Agents to browsers on this Mac (071 FR-002). Off by default (#4923): absent,
    /// as in settings saved before it, is off.
    var serveWebRemote: Bool?
    var servesWebRemote: Bool { serveWebRemote ?? false }

    /// The control plane serves here, beside this Mac's host (#6613): it goes first.
    var runsControlPlane: Bool { role == .runHere && movedTo == nil && receiving != true }

    /// Whether the control plane here takes the place of the stores set aside (#6769).
    /// Settings that could not be read say nothing, so nothing is deleted.
    var planeAside: StoresAside.Plane {
        if runsControlPlane { return .serving }
        return movedAt.map { .away(since: $0) } ?? .unknown
    }

    private static func localFile(_ paths: HostPaths, aside: Bool) -> URL {
        let suffix = aside ? ".unreadable" : ""
        if let root = paths.scratchRoot {
            return root.appendingPathComponent("hostSettings.\(paths.suffix)\(suffix).json")
        }
        return paths.hostRoot.appendingPathComponent("machine-settings", isDirectory: true)
            .appendingPathComponent("host\(suffix).json")
    }

    private static var legacyFile: URL {
        StoreLocations.settings(inHome: URL(fileURLWithPath: NSHomeDirectory(), isDirectory: true))
            .appendingPathComponent("host.json")
    }

    private static func dataIfPresent(_ file: URL) throws -> Data? {
        do { return try Data(contentsOf: file) }
        catch CocoaError.fileReadNoSuchFile { return nil }
    }

    /// Import only the entry for the current Bonjour name. Keep the shared file for other
    /// Macs and older builds. Publish the copy only if no launcher or save has put it there.
    private static func read(_ paths: HostPaths, aside: Bool = false, legacy: URL = legacyFile) throws -> Data? {
        let file = localFile(paths, aside: aside)
        if let data = try dataIfPresent(file) { return data }
        guard paths.scratchRoot == nil, let old = try dataIfPresent(legacy) else { return nil }
        guard let entries = try JSONSerialization.jsonObject(with: old) as? [String: Any] else {
            throw CocoaError(.fileReadCorruptFile)
        }
        let key = LocalHostName.current + (aside ? ".unreadable" : "")
        guard let entry = entries[key] else { return nil }
        let data = try JSONSerialization.data(withJSONObject: entry, options: [.fragmentsAllowed])
        let stage = file.deletingLastPathComponent().appendingPathComponent(".host-import-\(UUID())")
        defer { try? FileManager.default.removeItem(at: stage) }
        do {
            // store-bounds: not a store: migration copies the existing setting. New writes check its size.
            try StoreCoding.writeAtomically(data, to: stage, permissions: 0o600)
            try FileManager.default.linkItem(at: stage, to: file)
        } catch {
            // On a read-only volume, keep using the previous role. If another process
            // saved a local value, use that value.
            return try dataIfPresent(file) ?? data
        }
        return data
    }

    static let entryBytes = 64 * 1024

    private static func write(_ data: Data, _ paths: HostPaths, aside: Bool = false) -> Bool {
        guard data.count <= entryBytes else { return false }
        // store-bounds: kind=document; count=1 per file; record=64KiB; age=until-deleted; action=refuse; applied=on write
        return (try? StoreCoding.writeAtomically(data, to: localFile(paths, aside: aside), permissions: 0o600)) != nil
    }

    static func load(_ paths: HostPaths, legacy: URL = legacyFile) -> HostSettings {
        (try? read(paths, legacy: legacy)).flatMap { try? JSONDecoder().decode(HostSettings.self, from: $0) } ?? HostSettings()
    }

    /// What to tell the person when the saved settings would not decode, or nil.
    static func unreadableNote(_ paths: HostPaths) -> String? {
        let data: Data?
        do { data = try read(paths) }
        catch {
            return "The host settings could not be read. Dragon Rider starts with the defaults and keeps the file."
        }
        guard let data, (try? JSONDecoder().decode(HostSettings.self, from: data)) == nil else { return nil }
        return "The host settings could not be read. Dragon Rider starts with the defaults and keeps the earlier settings."
    }

    static let notKept = "Dragon Rider could not save the host settings. The settings hold until it quits. "
        + "The file can hold at most 64 KiB."

    /// A value that would not decode is copied aside first, so the defaults written now
    /// never take the only copy of what a newer build chose.
    /// One that could not be copied aside stays as it is. Nil when it was kept, else what to tell the person.
    @discardableResult
    func save(_ paths: HostPaths) -> String? {
        let old: Data?
        do { old = try Self.read(paths) }
        catch { return Self.notKept }
        if let old, (try? JSONDecoder().decode(HostSettings.self, from: old)) == nil {
            do {
                if try Self.read(paths, aside: true) == nil, !Self.write(old, paths, aside: true) {
                    return Self.notKept
                }
            } catch { return Self.notKept }
        }
        guard let data = try? JSONEncoder().encode(self), Self.write(data, paths) else { return Self.notKept }
        return nil
    }
}
