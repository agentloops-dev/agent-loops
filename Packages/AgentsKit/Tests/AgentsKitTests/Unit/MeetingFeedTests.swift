import AVFoundation
import Foundation
import Testing
@testable import AgentsKitCore

/// One stream's audio, to its transcriber and its diarizer (#7584), with a recorded made-up
/// line (`Fixtures/meetings/made-up-mic.wav`: macOS `say`, no real voice).
@Suite("Meeting feed")
struct MeetingFeedTests {
    static let file = URL(filePath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
        .appending(path: "Fixtures/meetings/made-up-mic.wav")

    /// What each consumer got, gathered off the realtime thread.
    final class Got: @unchecked Sendable {
        let lock = NSLock()
        var transcriber: [(frames: AVAudioFrameCount, rate: Double, start: TimeInterval)] = []
        var diarizer: [(count: Int, start: TimeInterval)] = []
    }

    /// The file in buffers of 341 frames (1,024 at 48 kHz), at 48 kHz stereo float, as a call app's tap gives it.
    static func played(into feed: MeetingFeed) throws -> TimeInterval {
        let audio = try AVAudioFile(forReading: file)
        let tap = try #require(AVAudioFormat(standardFormatWithSampleRate: 48_000, channels: 2))
        let converter = try #require(DictationAudio.converter(from: audio.processingFormat, to: tap))
        var seconds: TimeInterval = 0
        while audio.framePosition < audio.length {
            let buffer = try #require(AVAudioPCMBuffer(pcmFormat: audio.processingFormat, frameCapacity: 341))
            try audio.read(into: buffer, frameCount: 341)
            seconds += Double(buffer.frameLength) / audio.processingFormat.sampleRate
            if let converted = DictationAudio.convert(buffer, with: converter) { feed.append(converted) }
        }
        return seconds
    }

    @Test func eachConsumerGetsTheLineInItsFormatOnOneClock() throws {
        let feed = MeetingFeed()
        let got = Got()
        let analyser = try #require(AVAudioFormat(commonFormat: .pcmFormatInt16, sampleRate: 16_000, channels: 1, interleaved: true))
        feed.transcriber(analyser) { buffer, start in
            got.lock.withLock { got.transcriber.append((buffer.frameLength, buffer.format.sampleRate, start)) }
        }
        feed.diarizer { samples, start in got.lock.withLock { got.diarizer.append((samples.count, start)) } }
        let seconds = try Self.played(into: feed)

        #expect(abs(feed.fedSeconds - seconds) < 0.01)
        #expect(got.transcriber.allSatisfy { $0.rate == 16_000 })
        let heard = Double(got.diarizer.reduce(0) { $0 + $1.count }) / 16_000
        #expect(abs(heard - seconds) < 0.05, "the diarizer had \(heard) s of \(seconds) s")
        // Both are told the same start for each buffer, and the starts follow each other.
        #expect(got.transcriber.map(\.start) == got.diarizer.map(\.start))
        #expect(zip(got.diarizer.map(\.start), got.diarizer.map(\.start).dropFirst()).allSatisfy { $0 < $1 })
        #expect(got.diarizer.first?.start == 0)
        // The line is speech, not silence.
        #expect(feed.takeLevel() > 0.05)
        #expect(feed.takeLevel() == 0)
    }

    @Test func slowProcessorsKeepOnlyTheAlignedPrefix() async throws {
        typealias Chunk = (frames: Int, start: TimeInterval)
        let words = MeetingAudioQueue<Chunk>()
        let speakers = MeetingAudioQueue<Chunk>()
        let feed = MeetingFeed()
        let format = MeetingFeed.diarizerFormat
        let buffer = try #require(AVAudioPCMBuffer(pcmFormat: format, frameCapacity: 320))
        buffer.frameLength = 320
        let samples = try #require(buffer.floatChannelData?[0])
        for index in 0..<320 { samples[index] = 0 }

        feed.transcriber(format) { buffer, start in
            let frames = Int(buffer.frameLength)
            _ = words.append(seconds: Double(frames) / 16_000) { (frames, start) }
        }
        feed.diarizer { samples, start in
            _ = speakers.append(seconds: Double(samples.count) / 16_000) { (samples.count, start) }
        }

        // Hold both consumers while the producer offers 80 seconds, then drain slowly.
        for _ in 0..<4_000 { feed.append(buffer) }
        #expect(abs(feed.fedSeconds - 80) < 0.001)
        feed.close()
        let stoppedAt = ContinuousClock.now
        // Overflow must already have closed each queue.
        async let transcribed = Self.drain(words)
        async let diarized = Self.drain(speakers)
        let (wordChunks, speakerChunks) = try await (transcribed, diarized)
        let elapsed = stoppedAt.duration(to: .now)
        let bufferedSeconds = Double(speakerChunks.reduce(0) { $0 + $1.frames }) / 16_000

        #expect(wordChunks.count == 32)
        #expect(speakerChunks.count == 32)
        #expect(abs(bufferedSeconds - 0.64) < 0.001)
        #expect(wordChunks.map(\.start) == speakerChunks.map(\.start))
        for (index, chunk) in speakerChunks.enumerated() {
            #expect(abs(chunk.start - Double(index) * 0.02) < 0.001)
        }
        #expect(elapsed < .seconds(2))
        print("Meeting queue test: \(bufferedSeconds) s per processor, drain \(elapsed)")
    }

    private static func drain(_ queue: MeetingAudioQueue<(frames: Int, start: TimeInterval)>) async throws
        -> [(frames: Int, start: TimeInterval)] {
        var chunks: [(frames: Int, start: TimeInterval)] = []
        for await chunk in queue.stream {
            chunks.append(chunk)
            try await Task.sleep(for: .milliseconds(2))
        }
        return chunks
    }

    @Test func excessAudioReportsOneOverload() async {
        let queue = MeetingAudioQueue<Int>()
        #expect(!queue.append(seconds: 0.5) { 1 })
        #expect(queue.append(seconds: 0.02) { 2 })
        #expect(!queue.hasAudio)
        var iterator = queue.stream.makeAsyncIterator()
        #expect(await iterator.next() == nil)
    }

    @Test func aClosedFeedHandsNothingOn() throws {
        let feed = MeetingFeed()
        let got = Got()
        feed.diarizer { samples, start in got.lock.withLock { got.diarizer.append((samples.count, start)) } }
        feed.close()
        _ = try Self.played(into: feed)
        #expect(got.diarizer.isEmpty)
        #expect(feed.fedSeconds == 0)
    }
}
