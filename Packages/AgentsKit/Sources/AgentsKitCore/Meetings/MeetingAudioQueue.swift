import Foundation

/// A queue for one audio processor. Keep the contiguous prefix and close the queue at
/// the first missing chunk so the processor's sample clock never crosses a gap.
public final class MeetingAudioQueue<Chunk: Sendable>: @unchecked Sendable {
    // Up to eight seconds in the queue, plus the chunk a consumer is processing.
    public static var capacity: Int { 32 }
    public static var maximumChunkSeconds: TimeInterval { 0.25 }

    public let stream: AsyncStream<Chunk>
    private let input: AsyncStream<Chunk>.Continuation
    private let lock = NSLock()
    private var closed = false
    private var acceptedAudio = false

    public var hasAudio: Bool { lock.withLock { acceptedAudio } }

    public init() {
        (stream, input) = AsyncStream.makeStream(bufferingPolicy: .bufferingOldest(Self.capacity))
    }

    /// Returns false once for an overload. After that, the queue accepts no more audio.
    public func append(seconds: TimeInterval, _ makeChunk: () -> Chunk) -> Bool {
        lock.withLock {
            guard !closed else { return true }
            if seconds <= Self.maximumChunkSeconds {
                switch input.yield(makeChunk()) {
                case .enqueued:
                    acceptedAudio = true
                    return true
                case .terminated:
                    closed = true
                    return true
                case .dropped: break
                @unknown default: break
                }
            }
            closed = true
            input.finish()
            return false
        }
    }

    public func finish() {
        lock.withLock {
            closed = true
            input.finish()
        }
    }
}
