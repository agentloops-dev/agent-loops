import Foundation

/// The sizes of this client's own stores, sent to the control plane (#7204, epic #6669), so
/// Reports ▸ Store sizes shows them under Apps for this person. Sizes and counts only, never what
/// is stored. Shared by the Mac window and the Remote: each measures when it reaches the control
/// plane, then every `every` while it stays connected.
public enum ClientStoreReport {
    /// As often as the control plane measures its own (#6906): Reports calls one older than twice it stale.
    public static let every: Duration = .seconds(6 * 60 * 60)

    /// Why a cache is not measured: it did not open on this device.
    static let notOpenWords = "It did not open on this device."

    /// Each cache by its catalogue id; nil is one that did not open.
    public static func measure(caches: [(id: String, cache: (any CacheStore)?)]) async -> [DaemonAPI.ClientStoreSize] {
        var out: [DaemonAPI.ClientStoreSize] = []
        for (id, cache) in caches {
            guard let cache else {
                out.append(.init(id: id, why: notOpenWords))
                continue
            }
            let stats = await cache.stats()
            out.append(.init(id: id, bytes: stats.bytes, records: stats.count))
        }
        return out
    }

    #if canImport(Darwin)
    /// The share extension's inbox (`client.shared-inbox`); nil on a device with no app group.
    public static func sharedInbox(in container: URL? = nil) -> DaemonAPI.ClientStoreSize? {
        guard let measured = SharedInbox.measure(in: container) else { return nil }
        return .init(id: "client.shared-inbox", bytes: measured.bytes, records: measured.shares)
    }
    #endif

    /// Sends the measurement. A control plane too old for it, or one that does not answer, is no
    /// fault: the next measurement is sent the next time.
    public static func send(_ stores: [DaemonAPI.ClientStoreSize], on control: DaemonClient) async {
        guard !stores.isEmpty else { return }
        _ = try? await control.call(DaemonAPI.Method.reportsSendStoreSizes,
                                    DaemonAPI.ClientStoreSizes(stores: Array(stores.prefix(100))))
    }

    /// Measures and sends at once, then every `every`, until the task is cancelled.
    public static func keepSending(on control: DaemonClient, measure: @escaping @Sendable () async -> [DaemonAPI.ClientStoreSize]) async {
        while !Task.isCancelled {
            await send(await measure(), on: control)
            try? await Task.sleep(for: every)
        }
    }
}
