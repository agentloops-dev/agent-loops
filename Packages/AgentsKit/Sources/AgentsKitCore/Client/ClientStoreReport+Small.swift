import Foundation

/// The small stores of the Mac window and the Remote (#8377, after #7204): the key-value stores that `putEntry` bounds in
/// `UserDefaults`, and a few files. Each is measured by the keys or files it owns, so no store needs code of its own to be
/// counted. Sizes and counts only, never what is stored.
extension ClientStoreReport {
    /// A store kept in `UserDefaults`: the keys it owns, and what one of its records is.
    public struct DefaultsStore: Sendable {
        /// A record is a key, or each name, entry or item that a key holds (a list of folds is one key of many names).
        public enum Records: Sendable { case keys, items }

        public let id: String
        public let records: Records
        public let owns: @Sendable (String) -> Bool

        public init(_ id: String, records: Records = .keys, owns: @escaping @Sendable (String) -> Bool) {
            self.id = id
            self.records = records
            self.owns = owns
        }

        /// A store of the keys named.
        public static func keys(_ id: String, _ keys: Set<String>, records: Records = .keys) -> DefaultsStore {
            DefaultsStore(id, records: records) { keys.contains($0) }
        }
    }

    /// The stores in defaults that the Mac window and the Remote both keep. `newSessionFolders` are the keys of the folders
    /// New Session (and the window) was last in; `newSessionProjects` the key of its folder for each project.
    public static func sharedDefaultsStores(newSessionFolders: Set<String>, newSessionProjects: String) -> [DefaultsStore] {
        let choices = Set(DisplayPreference.mirrored.filter { $0.value == .string }.keys)
        // Every control plane's pins are under `machineLockPin` (`machineLockPin.<key>`, `…:<person>`, `….lock`).
        let lockPin = "machineLockPin"
        let underPin = { @Sendable (key: String) in key == lockPin || key.hasPrefix(lockPin + ".") || key.hasPrefix(lockPin + ":") }
        return [
            .keys("client.choices", choices),
            DefaultsStore("client.drafts") { $0.hasPrefix(DraftStore.prefix) && !isStartForm($0) },
            DefaultsStore("client.start-form", owns: isStartForm),
            DefaultsStore("client.folds", records: .items) { $0.hasPrefix("sidebar.folds") || $0.hasPrefix("sidebar.folded") },
            DefaultsStore("client.open-sessions", records: .items) { $0.hasPrefix("sidebar.openSessions") },
            .keys("client.new-session-folder", newSessionFolders),
            .keys("client.new-session-projects", [newSessionProjects], records: .items),
            .keys("client.pinned-machines", [MachinePins.key], records: .items),
            .keys("client.recent-machines", [MachinePickerChoice.recentKey], records: .items),
            .keys("client.start-folders", [StartFolders.key], records: .items),
            DefaultsStore("client.lock-pins") { underPin($0) && !$0.hasSuffix(".lock") },
            DefaultsStore("client.locks") { underPin($0) && $0.hasSuffix(".lock") },
            DefaultsStore("client.work-remembered") { $0.hasPrefix(WorkRemembered.prefix) },
        ]
    }

    /// The start form's key, in the ordinary scope or another root's: `draft.start`, `draft.root:<name>.start`.
    static func isStartForm(_ key: String) -> Bool {
        key == DraftStore.prefix + "start" || (key.hasPrefix(DraftStore.prefix + "root:") && key.hasSuffix(".start"))
    }

    /// Each store's keys in `defaults`: the bytes of the keys and their values, and the records.
    public static func measure(defaults: UserDefaults, stores: [DefaultsStore]) -> [DaemonAPI.ClientStoreSize] {
        let kept = defaults.dictionaryRepresentation()
        return stores.map { store in
            var bytes = 0, records = 0
            for (key, value) in kept where store.owns(key) {
                bytes += key.utf8.count + Self.bytes(of: value)
                records += store.records == .keys ? 1 : items(in: value)
            }
            return .init(id: store.id, bytes: bytes, records: records)
        }
    }

    /// The bytes of a value as defaults hold it: text as UTF-8, a number or a date as 8.
    static func bytes(of value: Any) -> Int {
        switch value {
        case let text as String: text.utf8.count
        case let data as Data: data.count
        case let list as [Any]: list.reduce(0) { $0 + bytes(of: $1) }
        case let map as [String: Any]: map.reduce(0) { $0 + $1.key.utf8.count + bytes(of: $1.value) }
        default: 8
        }
    }

    /// How many names, entries or items a value holds: a list's or a map's, also one kept as JSON; lines of text.
    static func items(in value: Any) -> Int {
        switch value {
        case let list as [Any]: return list.count
        case let map as [String: Any]: return map.count
        case let data as Data:
            return (try? JSONSerialization.jsonObject(with: data)).map(items(inJSON:)) ?? 1
        case let text as String:
            if let json = try? JSONSerialization.jsonObject(with: Data(text.utf8)), json is [Any] || json is [String: Any] {
                return items(inJSON: json)
            }
            return text.split(separator: "\n").count
        default: return 1
        }
    }

    private static func items(inJSON json: Any) -> Int {
        switch json {
        case let list as [Any]: list.count
        case let map as [String: Any]: map.count
        default: 1
        }
    }

    /// A store kept as files: the bytes and the count of the files at `urls`, a folder's taken whole. None there is an
    /// empty store.
    public static func files(_ id: String, at urls: [URL]) -> DaemonAPI.ClientStoreSize {
        let manager = FileManager.default
        var bytes = 0, records = 0
        func add(_ url: URL) {
            guard let size = (try? url.resourceValues(forKeys: [.fileSizeKey]))?.fileSize else { return }
            bytes += size
            records += 1
        }
        for url in urls {
            var isFolder: ObjCBool = false
            guard manager.fileExists(atPath: url.path, isDirectory: &isFolder) else { continue }
            guard isFolder.boolValue else { add(url); continue }
            let inside = manager.enumerator(at: url, includingPropertiesForKeys: [.isRegularFileKey, .fileSizeKey])
            while let file = inside?.nextObject() as? URL {
                if (try? file.resourceValues(forKeys: [.isRegularFileKey]))?.isRegularFile == true { add(file) }
            }
        }
        return .init(id: id, bytes: bytes, records: records)
    }

    /// Why the artifact downloads are not measured: each is a file the person chose where to keep.
    public static let artifactDownload = DaemonAPI.ClientStoreSize(
        id: "client.artifact-download", why: "Each download is a file the person keeps where they chose; the app does not follow it.")
}
