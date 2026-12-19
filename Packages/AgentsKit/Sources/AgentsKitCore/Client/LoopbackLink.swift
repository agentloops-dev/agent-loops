import Foundation

/// A link to a server on the machine that wrote it (#8881): `http://localhost:3000`, as an
/// agent writes one for a server it started. The address is the session's machine's own, so
/// a client on another machine opens it in that machine's browser (`MachineBrowser.open`),
/// not in its own, where nothing listens. `Web/src/model/loopbackLink.ts` says the same.
public enum LoopbackLink {
    /// Whether `url` is an http or https link whose host is `localhost`, a name under
    /// `.localhost`, an address in 127.0.0.0/8, `::1` or `0.0.0.0`.
    public static func isLoopback(_ url: URL) -> Bool {
        guard let scheme = url.scheme?.lowercased(), scheme == "http" || scheme == "https",
              var host = url.host(percentEncoded: false)?.lowercased() else { return false }
        // Foundation gives an IPv6 host with or without its brackets, by OS version.
        if host.hasPrefix("["), host.hasSuffix("]") { host = String(host.dropFirst().dropLast()) }
        // A name written whole ends in a dot.
        if host.hasSuffix(".") { host.removeLast() }
        if host == "localhost" || host.hasSuffix(".localhost") { return true }
        if host == "::1" || host == "0:0:0:0:0:0:0:1" || host == "0.0.0.0" { return true }
        let parts = host.split(separator: ".", omittingEmptySubsequences: false)
        return parts.count == 4 && parts[0] == "127" && parts.allSatisfy { UInt8($0) != nil }
    }
}
