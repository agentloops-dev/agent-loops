import Foundation
import Synchronization

/// A queue for one audio processor. Keep the contiguous prefix and close the queue at
/// the first missing chunk so the processor's sample clock never crosses a gap.
public final class MeetingAudioQueue<Chunk: Sendable>: Sendable {
    // Up to eight seconds in the queue, plus the chunk a consumer is processing.
    public static var capacity: Int { 32 }
    public static var maximumChunkSeconds: TimeInterval { 0.25 }

    public let stream: AsyncStream<Chunk>
    private let input: AsyncStream<Chunk>.Continuation
    private struct State: Sendable {
        var closed = false
        var acceptedAudio = false
    }
    private let state = Mutex(State())

    public var hasAudio: Bool { state.withLock { $0.acceptedAudio } }

    public init() {
        (stream, input) = AsyncStream.makeStream(bufferingPolicy: .bufferingOldest(Self.capacity))
    }

    /// Returns false once for an overload. After that, the queue accepts no more audio.
    public func append(seconds: TimeInterval, _ makeChunk: () -> Chunk) -> Bool {
        state.withLock { state in
            guard !state.closed else { return true }
            if seconds <= Self.maximumChunkSeconds {
                switch input.yield(makeChunk()) {
                case .enqueued:
                    state.acceptedAudio = true
                    return true
                case .terminated:
                    state.closed = true
                    return true
                case .dropped: break
                @unknown default: break
                }
            }
            state.closed = true
            input.finish()
            return false
        }
    }

    public func finish() {
        state.withLock { state in
            state.closed = true
            input.finish()
        }
    }
}
