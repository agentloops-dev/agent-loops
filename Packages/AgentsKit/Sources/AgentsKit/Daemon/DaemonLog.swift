import Foundation
import Synchronization

/// Where the daemon says what happened. Rolled, because it outlives every window and a
/// long-lived writer with no limit fills a disk eventually.
///
/// One handle, kept open for appending, and one formatter (#177): a runtime that floods
/// stderr writes here per chunk, and opening, seeking and closing the file and building
/// a formatter for each line cost more than the line. The size is counted as lines are
/// written, so rolling needs no `stat`; the path is looked at again every
/// `checkEvery` lines, so a log moved or removed by hand is started afresh.
public final class DaemonLog: Sendable {
    public static let shared = DaemonLog()

    private struct State {
        var url: URL?
        var handle: FileHandle?
        var size = 0
        var inode: UInt64 = 0
        var sinceCheck = 0
        var formatter = ISO8601DateFormatter()
    }
    private let state = Mutex(State())
    private let limit: Int
    private let checkEvery = 256

    init(limit: Int = 4 * 1024 * 1024) {
        self.limit = limit
    }

    deinit { state.withLock { try? $0.handle?.close() } }

    public func setDestination(_ url: URL?) {
        state.withLock { state in
            close(&state)
            state.url = url
        }
    }

    public func write(_ message: String) {
        state.withLock { state in
            guard let url = state.url else { return }
            let line = Data("\(state.formatter.string(from: Date())) \(message)\n".utf8)
            if state.handle != nil, state.size + line.count > limit { roll(url, state: &state) }
            if state.handle != nil {
                state.sinceCheck += 1
                if state.sinceCheck >= checkEvery {
                    state.sinceCheck = 0
                    if Self.inode(of: url) != state.inode { close(&state) }
                }
            }
            guard let handle = state.handle ?? openLog(url, state: &state) else { return }
            do {
                try handle.write(contentsOf: line)
                state.size += line.count
            } catch {
                close(&state)
            }
        }
    }

    /// The log, opened for appending, with its size and inode noted.
    private func openLog(_ url: URL, state: inout State, rolling: Bool = true) -> FileHandle? {
        let fd = open(url.path, O_WRONLY | O_APPEND | O_CREAT | O_CLOEXEC, 0o644)
        guard fd >= 0 else { return nil }
        let opened = FileHandle(fileDescriptor: fd, closeOnDealloc: true)
        var info = stat()
        if fstat(fd, &info) == 0 {
            state.size = Int(info.st_size)
            state.inode = UInt64(info.st_ino)
        }
        if rolling, state.size > limit {
            try? opened.close()
            roll(url, state: &state)
            return openLog(url, state: &state, rolling: false)
        }
        state.handle = opened
        state.sinceCheck = 0
        return opened
    }

    private func close(_ state: inout State) {
        try? state.handle?.close()
        state.handle = nil
    }

    /// The current log becomes `<name>.previous.log`, replacing the one before.
    private func roll(_ url: URL, state: inout State) {
        close(&state)
        let previous = url.deletingPathExtension().appendingPathExtension("previous.log")
        try? FileManager.default.removeItem(at: previous)
        try? FileManager.default.moveItem(at: url, to: previous)
        state.size = 0
    }

    private static func inode(of url: URL) -> UInt64? {
        var info = stat()
        guard stat(url.path, &info) == 0 else { return nil }
        return UInt64(info.st_ino)
    }
}
