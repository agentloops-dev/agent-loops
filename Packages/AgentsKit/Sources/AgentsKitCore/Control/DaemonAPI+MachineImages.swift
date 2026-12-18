import Foundation

/// Tested machine images (#9619, #9620, design #9622): a person's private snapshots in their
/// DigitalOcean account, built on a builder, checked on a separate verifier, and offered by New
/// Machine. The control plane keeps the catalog; the image bytes stay with the provider.
public extension DaemonAPI.Method {
    /// `MachineImagesList` → `MachineImages`: one provider and region, in one page.
    static let machineImagesList = "machineImages/list"
    /// `MachineImagesRefresh` → `MachineImages`: build one now, or queue one.
    static let machineImagesRefresh = "machineImages/refresh"
    /// `MachineImageRetire` → `MachineImages`: stop using one and delete its snapshot.
    static let machineImagesRetire = "machineImages/retire"
}

public extension DaemonAPI {
    /// The provider preset that can have tested images; others show no image controls.
    static let machineImagePreset = "digitalocean-api"

    /// A tested image's state.
    enum MachineImageState: String, Codable, Sendable, Hashable {
        case building, verifying, ready, failed, retiring
    }

    /// One tested image. It holds no secret, path, repository or host identity.
    struct MachineImage: Codable, Sendable, Hashable, Identifiable {
        public var id: String
        public var provider: ProviderID
        public var region: String
        public var architecture: String?
        /// The base it was built from, such as `ubuntu-24-04-x64`.
        public var os: String?
        public var setupFingerprint: String?
        public var securityRevision: Int?
        /// Ready, compatible and at or above the security floor: New Machine may use it.
        public var eligible: Bool
        public var state: MachineImageState
        public var generation: Int
        public var createdAt: Date
        public var verifiedAt: Date?
        public var lastUsedAt: Date?
        public var failureCode: String?
        public var sizeGB: Double?
        public var cleanupFailing: Bool?

        public init(id: String, provider: ProviderID, region: String, architecture: String? = nil, os: String? = nil,
                    setupFingerprint: String? = nil, securityRevision: Int? = nil, eligible: Bool,
                    state: MachineImageState, generation: Int, createdAt: Date, verifiedAt: Date? = nil,
                    lastUsedAt: Date? = nil, failureCode: String? = nil, sizeGB: Double? = nil, cleanupFailing: Bool? = nil) {
            self.id = id
            self.provider = provider
            self.region = region
            self.architecture = architecture
            self.os = os
            self.setupFingerprint = setupFingerprint
            self.securityRevision = securityRevision
            self.eligible = eligible
            self.state = state
            self.generation = generation
            self.createdAt = createdAt
            self.verifiedAt = verifiedAt
            self.lastUsedAt = lastUsedAt
            self.failureCode = failureCode
            self.sizeGB = sizeGB
            self.cleanupFailing = cleanupFailing
        }
    }

    /// One build of a tested image.
    struct MachineImageBuild: Codable, Sendable, Hashable, Identifiable {
        public enum Stage: String, Codable, Sendable, Hashable {
            case builder, snapshot, verify, done, failed
        }

        public var id: String
        public var imageId: String
        public var generation: Int
        public var stage: Stage
        public var startedAt: Date
        public var finishedAt: Date?
        public var errorCode: String?

        public init(id: String, imageId: String, generation: Int, stage: Stage, startedAt: Date,
                    finishedAt: Date? = nil, errorCode: String? = nil) {
            self.id = id
            self.imageId = imageId
            self.generation = generation
            self.stage = stage
            self.startedAt = startedAt
            self.finishedAt = finishedAt
            self.errorCode = errorCode
        }

        /// It runs still: a builder, a snapshot or a verifier.
        public var isActive: Bool { stage == .builder || stage == .snapshot || stage == .verify }
    }

    /// A person's image policy for one provider and region.
    struct MachineImagePolicy: Codable, Sendable, Hashable {
        public var version: Int
        public var desiredFingerprint: String
        public var minimumSecurityRevision: Int
        public var readyImageId: String?
        public var cooldownUntil: Date?
        public var refreshQueued: Bool?

        public init(version: Int, desiredFingerprint: String, minimumSecurityRevision: Int, readyImageId: String? = nil,
                    cooldownUntil: Date? = nil, refreshQueued: Bool? = nil) {
            self.version = version
            self.desiredFingerprint = desiredFingerprint
            self.minimumSecurityRevision = minimumSecurityRevision
            self.readyImageId = readyImageId
            self.cooldownUntil = cooldownUntil
            self.refreshQueued = refreshQueued
        }
    }

    /// The tested images of one provider and region, newest first, with the builds and the policy.
    struct MachineImages: Codable, Sendable, Hashable {
        public var images: [MachineImage]
        public var builds: [MachineImageBuild]
        public var policy: MachineImagePolicy
        public var updatedAt: Date?

        public init(images: [MachineImage], builds: [MachineImageBuild], policy: MachineImagePolicy, updatedAt: Date? = nil) {
            self.images = images
            self.builds = builds
            self.policy = policy
            self.updatedAt = updatedAt
        }
    }

    /// `machineImages/list`.
    struct MachineImagesList: Codable, Sendable, Hashable {
        public var provider: ProviderID
        public var region: String
        public init(provider: ProviderID, region: String) {
            self.provider = provider
            self.region = region
        }
    }

    /// `machineImages/refresh`: a second request while a build runs returns it.
    struct MachineImagesRefresh: Codable, Sendable, Hashable {
        public var provider: ProviderID
        public var region: String
        public var idempotencyKey: String?
        public var expectedVersion: Int?
        public init(provider: ProviderID, region: String, idempotencyKey: String? = nil, expectedVersion: Int? = nil) {
            self.provider = provider
            self.region = region
            self.idempotencyKey = idempotencyKey
            self.expectedVersion = expectedVersion
        }
    }

    /// `machineImages/retire`.
    struct MachineImageRetire: Codable, Sendable, Hashable {
        public var provider: ProviderID
        public var region: String
        public var id: String
        public var expectedVersion: Int?
        public init(provider: ProviderID, region: String, id: String, expectedVersion: Int? = nil) {
            self.provider = provider
            self.region = region
            self.id = id
            self.expectedVersion = expectedVersion
        }
    }

    /// How `providers/create` uses a tested image: `fresh` sets up from scratch; `tested` uses
    /// the chosen image and fails with reason `image_unavailable` when it cannot; `auto` falls
    /// back and says why.
    enum ImagePreference: String, Codable, Sendable, Hashable {
        case fresh, tested, auto
    }
}

/// What New Machine shows of a provider and region's tested images (gate 2 of #9622): the image
/// it offers, a build that runs, a refresh that failed, and an older image under the security floor.
public struct MachineImageChoice: Equatable, Sendable {
    /// The eligible image New Machine offers: the policy's ready one, else the newest eligible.
    public var image: DaemonAPI.MachineImage?
    /// The build that runs now.
    public var building: DaemonAPI.MachineImageBuild?
    /// A refresh waits for the cooldown or the running build.
    public var queued: Bool
    /// The newest build failed, and none runs: its bounded code.
    public var failureCode: String?
    /// A ready image is there but under the security floor, so it cannot be used.
    public var belowSecurityFloor: Bool
    /// When a queued refresh may start: after a passing build, a new one waits 24 hours.
    public var cooldownUntil: Date?

    public init(_ images: DaemonAPI.MachineImages) {
        let eligible = images.images.filter { $0.eligible && $0.state == .ready }
        image = eligible.first { $0.id == images.policy.readyImageId } ?? eligible.first
        building = images.builds.filter(\.isActive).max { $0.startedAt < $1.startedAt }
        queued = images.policy.refreshQueued == true && building == nil
        cooldownUntil = images.policy.cooldownUntil
        let newest = images.builds.max { $0.startedAt < $1.startedAt }
        failureCode = building == nil && newest?.stage == .failed ? (newest?.errorCode ?? "failed") : nil
        belowSecurityFloor = images.images.contains {
            $0.state == .ready && !$0.eligible && ($0.securityRevision ?? 0) < images.policy.minimumSecurityRevision
        }
    }

    /// A refresh is running or waiting, so a second one is not offered.
    public var refreshing: Bool { building != nil || queued }
}

/// The words of New Machine's tested image section (gate 2 of #9622), the same on every client
/// that draws it.
public enum MachineImageWords {
    public static let title = "Start from a tested image"
    public static let fresh = "Set up from scratch"
    public static let privacy = "Private to this account. Your machine gets a new identity, checks out the current branch, and runs its own setup checks."
    public static let noImage = "No tested image for this provider, region, and setup."
    public static let belowSecurityFloor = "Previous image no longer meets security requirements."
    public static let refreshFailed = "Image refresh failed verification. No new image was published."
    public static let refreshCouldNotStart = "Refresh could not start. Try again."
    /// The question when the chosen image went before the make (`image_unavailable`).
    public static let unavailable = "The tested image is unavailable. Continue with fresh setup?"
    public static let continueFresh = "Continue with Fresh Setup"
    public static let refresh = "Refresh Image"
    public static let create = "Create a Tested Image"
    public static let retry = "Retry"

    /// The refresh button's title: Create when there is no image, Retry after a failure.
    public static func refreshTitle(_ choice: MachineImageChoice) -> String {
        if choice.failureCode != nil { return retry }
        return choice.image == nil ? create : refresh
    }

    /// *Ubuntu 24.04 x64 · verified today*.
    public static func imageLine(_ image: DaemonAPI.MachineImage, now: Date = .now, calendar: Calendar = .current) -> String {
        var parts = [osName(image.os ?? "Linux")]
        if let verified = image.verifiedAt {
            parts.append("verified " + day(verified, now: now, calendar: calendar))
        }
        return parts.joined(separator: " · ")
    }

    /// `ubuntu-24-04-x64` as a person reads it: *Ubuntu 24.04 x64*.
    public static func osName(_ slug: String) -> String {
        var words: [String] = []
        var version: [String] = []
        func flush() {
            if !version.isEmpty { words.append(version.joined(separator: ".")) }
            version = []
        }
        for token in slug.split(separator: "-").map(String.init) {
            if token.allSatisfy(\.isNumber) {
                version.append(token)
                continue
            }
            flush()
            words.append(words.isEmpty ? token.prefix(1).uppercased() + token.dropFirst() : token)
        }
        flush()
        return words.joined(separator: " ")
    }

    /// The line of a refresh that runs or waits: *Refreshing image · verifying…*.
    public static func refreshingLine(_ choice: MachineImageChoice, now: Date = .now) -> String? {
        if let building = choice.building {
            let stage = switch building.stage {
            case .builder: "building…"
            case .snapshot: "taking a snapshot…"
            default: "verifying…"
            }
            return "Refreshing image · \(stage)"
        }
        guard choice.queued else { return nil }
        if let until = choice.cooldownUntil, until > now { return "Refresh queued · it starts after the cooldown." }
        return "Refresh queued · starting…"
    }

    /// *Code: verify_failed*, under a failed refresh.
    public static func failureLine(_ code: String) -> String { "Code: \(code)" }

    /// *Last update 2 minutes ago*, for the cached catalog.
    public static func lastUpdate(_ readAt: Date, now: Date = .now) -> String {
        let seconds = max(0, Int(now.timeIntervalSince(readAt)))
        switch seconds {
        case ..<60: return "Last update just now"
        case ..<3600: return "Last update \(plural(seconds / 60, "minute")) ago"
        case ..<86400: return "Last update \(plural(seconds / 3600, "hour")) ago"
        default: return "Last update \(plural(seconds / 86400, "day")) ago"
        }
    }

    private static func plural(_ n: Int, _ word: String) -> String { n == 1 ? "1 \(word)" : "\(n) \(word)s" }

    private static func day(_ date: Date, now: Date, calendar: Calendar) -> String {
        let days = calendar.dateComponents([.day], from: calendar.startOfDay(for: date), to: calendar.startOfDay(for: now)).day ?? 0
        switch days {
        case ...0: return "today"
        case 1: return "yesterday"
        default: return "\(days) days ago"
        }
    }
}
