// Submit a version for App Review (#3657): the iOS version of the App Store record (Loops, Apple
// ID 6817621595; iPhone and iPad only since #4229), with the newest processed (VALID) build of
// that version, through the App Store Connect API. app-store.yml runs it only after a person approved the
// `app-store` environment's gate; it never runs on its own.
//
//   swift scripts/asc-submit.swift 0.3.0             submit now, when the build is VALID
//   swift scripts/asc-submit.swift 0.3.0 --wait 60   wait for the build, for up to 60 minutes
//
// For each platform it finds or makes the App Store version (or renames the one still being
// prepared), sets its build, sets "What's New" to WHATS_NEW when given and App Store Connect
// takes it (a first version has none), adds the version to an open review submission (or a new
// one) and submits that. The last line it prints is the build number it submitted.
//
// A 409 on the review item is two answers (#8826). When the submission's items already include
// this version, a previous run stopped before it submitted, and this run submits. Any other 409
// is a refusal (a missing listing field, for example): the script prints App Store Connect's
// response and does not submit the empty review submission.
//
// It exits 0 when it is submitted, 1 when App Store Connect refuses or the wait runs out, and
// 2 on a usage or key problem. The key is ASC_KEY_ID, ASC_ISSUER_ID and ASC_KEY_PATH, as for
// asc-builds.swift; without them, ~/.private_keys/asc.env and the AuthKey_<id>.p8 beside it.
// lint/swift/asc-submit-selftest.sh sets ASC_SUBMIT_REPLIES to canned replies and makes no request.
import CryptoKit
import Foundation

let appID = "6817621595"
let platforms = ["IOS"]

func fail(_ message: String, _ code: Int32 = 2) -> Never {
    FileHandle.standardError.write(Data((message + "\n").utf8))
    exit(code)
}

var args = Array(CommandLine.arguments.dropFirst())
var waitMinutes = 0.0
if let i = args.firstIndex(of: "--wait") {
    guard i + 1 < args.count, let minutes = Double(args[i + 1]) else { fail("--wait needs minutes") }
    waitMinutes = minutes
    args.removeSubrange(i...(i + 1))
}
guard args.count == 1 else { fail("usage: asc-submit.swift VERSION [--wait MINUTES]") }
let version = args[0]

let env = ProcessInfo.processInfo.environment
let whatsNew = String((env["WHATS_NEW"] ?? "").trimmingCharacters(in: .whitespacesAndNewlines).prefix(4000))
typealias JSON = [String: Any]

/// Canned replies for lint/swift/asc-submit-selftest.sh. When ASC_SUBMIT_REPLIES is set, this run
/// reads no key and makes no request, so a test cannot reach App Store Connect.
let fixturePath = env["ASC_SUBMIT_REPLIES"] ?? ""
let fixtureMode = !fixturePath.isEmpty
// The run is one request at a time. These are not shared across tasks; the script's top-level
// vars are on the main actor, and perform is not.
nonisolated(unsafe) var fixtureReplies: [(status: Int, body: Data)] = []
nonisolated(unsafe) var fixtureLog: URL?
if fixtureMode {
    guard let raw = try? Data(contentsOf: URL(fileURLWithPath: fixturePath)),
          let rows = try? JSONSerialization.jsonObject(with: raw) as? [Any] else {
        fail("Cannot read ASC_SUBMIT_REPLIES at \(fixturePath)")
    }
    for (index, row) in rows.enumerated() {
        guard let row = row as? JSON else { fail("ASC_SUBMIT_REPLIES reply \(index + 1) is not an object") }
        guard let status = row["status"] as? Int else {
            fail("ASC_SUBMIT_REPLIES reply \(index + 1) needs an integer status")
        }
        let bodyObject = row["body"] ?? JSON()
        guard JSONSerialization.isValidJSONObject(bodyObject),
              let encoded = try? JSONSerialization.data(withJSONObject: bodyObject) else {
            fail("ASC_SUBMIT_REPLIES reply \(index + 1) body is not JSON")
        }
        fixtureReplies.append((status, encoded))
    }
    if let log = env["ASC_SUBMIT_LOG"], !log.isEmpty { fixtureLog = URL(fileURLWithPath: log) }
}

var keyID = ""
var issuerID = ""
var signingKey: P256.Signing.PrivateKey?
if !fixtureMode {
    keyID = env["ASC_KEY_ID"] ?? ""
    issuerID = env["ASC_ISSUER_ID"] ?? ""
    var keyPath = env["ASC_KEY_PATH"] ?? ""
    let keys = FileManager.default.homeDirectoryForCurrentUser.appending(path: ".private_keys")
    if keyID.isEmpty || issuerID.isEmpty,
       let file = try? String(contentsOf: keys.appending(path: "asc.env"), encoding: .utf8) {
        for line in file.split(separator: "\n") {
            let pair = line.split(separator: "=", maxSplits: 1).map(String.init)
            guard pair.count == 2 else { continue }
            if pair[0] == "ASC_KEY_ID", keyID.isEmpty { keyID = pair[1] }
            if pair[0] == "ASC_ISSUER_ID", issuerID.isEmpty { issuerID = pair[1] }
        }
    }
    if keyPath.isEmpty { keyPath = keys.appending(path: "AuthKey_\(keyID).p8").path }
    guard !keyID.isEmpty, !issuerID.isEmpty else {
        fail("No ASC_KEY_ID and ASC_ISSUER_ID, and no ~/.private_keys/asc.env")
    }
    guard let pem = try? String(contentsOfFile: keyPath, encoding: .utf8),
          let key = try? P256.Signing.PrivateKey(pemRepresentation: pem) else {
        fail("Cannot read the key at \(keyPath)")
    }
    signingKey = key
}

func base64URL(_ data: Data) -> String {
    data.base64EncodedString().replacingOccurrences(of: "+", with: "-")
        .replacingOccurrences(of: "/", with: "_").replacingOccurrences(of: "=", with: "")
}

/// A token good for 15 minutes, made fresh for each request.
func token() throws -> String {
    let now = Int(Date().timeIntervalSince1970)
    let header = try JSONSerialization.data(withJSONObject: ["alg": "ES256", "kid": keyID, "typ": "JWT"])
    let claims = try JSONSerialization.data(withJSONObject: [
        "iss": issuerID, "iat": now, "exp": now + 900, "aud": "appstoreconnect-v1",
    ] as [String: Any])
    let input = base64URL(header) + "." + base64URL(claims)
    guard let key = signingKey else { fail("No App Store Connect key", 2) }
    let signature = try key.signature(for: Data(input.utf8))
    return input + "." + base64URL(signature.rawRepresentation)
}

func appleSaid(_ method: String, _ path: String, _ status: Int, _ data: Data) -> String {
    "\(method) \(path): App Store Connect said \(status): \(String(decoding: data, as: UTF8.self))"
}

/// The requests a fixture run made, one JSON object per line. The token is not written.
func appendFixtureLog(_ method: String, _ path: String, _ query: [String: String], _ body: JSON?) {
    guard let fixtureLog else { return }
    var record: JSON = ["method": method, "path": path]
    if !query.isEmpty { record["query"] = query }
    if let body { record["body"] = ["data": body] }
    guard let line = try? JSONSerialization.data(withJSONObject: record) else { fail("Cannot encode the fixture log", 1) }
    let payload = line + Data("\n".utf8)
    if FileManager.default.fileExists(atPath: fixtureLog.path),
       let handle = try? FileHandle(forWritingTo: fixtureLog) {
        defer { try? handle.close() }
        do {
            try handle.seekToEnd()
            try handle.write(contentsOf: payload)
        } catch {
            fail("Cannot write ASC_SUBMIT_LOG at \(fixtureLog.path)", 1)
        }
    } else if (try? payload.write(to: fixtureLog)) == nil {
        fail("Cannot write ASC_SUBMIT_LOG at \(fixtureLog.path)", 1)
    }
}

/// One request's status and body. A fixture run never opens a connection.
func perform(_ method: String, _ path: String, _ query: [String: String], _ body: JSON?) async throws -> (Int, Data) {
    if fixtureMode {
        appendFixtureLog(method, path, query, body)
        guard !fixtureReplies.isEmpty else { fail("fixture has no reply for \(method) \(path)", 1) }
        let reply = fixtureReplies.removeFirst()
        return (reply.status, reply.body)
    }
    // Read again so a fixture run cannot reach App Store Connect when fixtureMode was wrong.
    if !(ProcessInfo.processInfo.environment["ASC_SUBMIT_REPLIES"] ?? "").isEmpty {
        fail("ASC_SUBMIT_REPLIES is set, so this run does not call App Store Connect", 1)
    }
    var url = URLComponents(string: "https://api.appstoreconnect.apple.com" + path)!
    if !query.isEmpty {
        url.queryItems = query.sorted { $0.key < $1.key }.map { .init(name: $0.key, value: $0.value) }
    }
    var request = URLRequest(url: url.url!)
    request.httpMethod = method
    request.setValue("Bearer \(try token())", forHTTPHeaderField: "Authorization")
    if let body {
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.httpBody = try JSONSerialization.data(withJSONObject: ["data": body])
    }
    let (data, response) = try await URLSession.shared.data(for: request)
    return ((response as? HTTPURLResponse)?.statusCode ?? 0, data)
}

/// One request; its status and its body. A status App Store Connect refuses fails, unless allowed.
func exchange(_ method: String, _ path: String, _ query: [String: String] = [:], body: JSON? = nil,
              allow: Set<Int> = []) async throws -> (Int, Data) {
    let (status, data) = try await perform(method, path, query, body)
    guard (200..<300).contains(status) || allow.contains(status) else {
        fail(appleSaid(method, path, status, data), 1)
    }
    return (status, data)
}

/// One request; its status and its JSON. A status App Store Connect refuses fails, unless allowed.
@discardableResult
func call(_ method: String, _ path: String, _ query: [String: String] = [:], body: JSON? = nil,
          allow: Set<Int> = []) async throws -> (Int, JSON) {
    let (status, data) = try await exchange(method, path, query, body: body, allow: allow)
    return (status, (try? JSONSerialization.jsonObject(with: data) as? JSON) ?? [:])
}

func items(_ json: JSON) -> [JSON] { json["data"] as? [JSON] ?? [] }
func id(_ item: JSON?) -> String? { item?["id"] as? String }
func attribute(_ item: JSON, _ name: String) -> String? { (item["attributes"] as? JSON)?[name] as? String }
func ref(_ type: String, _ id: String) -> JSON { ["data": ["type": type, "id": id]] }

/// The App Store version a review submission item points at, when the item names one.
func linkedVersion(_ item: JSON) -> String? {
    guard let relationships = item["relationships"] as? JSON,
          let version = relationships["appStoreVersion"] as? JSON,
          let data = version["data"] as? JSON,
          let found = data["id"] as? String, !found.isEmpty else { return nil }
    return found
}

func submissionIncludes(_ json: JSON, _ versionID: String) -> Bool {
    items(json).contains { linkedVersion($0) == versionID }
}

/// The newest VALID build of this version on a platform: its id and its build number.
func build(_ platform: String) async throws -> (id: String, number: String)? {
    let (_, json) = try await call("GET", "/v1/builds", [
        "filter[app]": appID, "filter[preReleaseVersion.version]": version,
        "filter[preReleaseVersion.platform]": platform, "filter[processingState]": "VALID",
        "sort": "-uploadedDate", "limit": "1", "fields[builds]": "version",
    ])
    guard let first = items(json).first, let id = id(first), let number = attribute(first, "version") else { return nil }
    return (id, number)
}

/// The App Store version for this version string on a platform: the one there is, the one still
/// being prepared renamed to it (a record has one editable version), or a new one.
func appStoreVersion(_ platform: String) async throws -> String {
    let (_, same) = try await call("GET", "/v1/apps/\(appID)/appStoreVersions",
                                   ["filter[platform]": platform, "filter[versionString]": version])
    if let found = id(items(same).first) { return found }
    let (_, editable) = try await call("GET", "/v1/apps/\(appID)/appStoreVersions",
                                       ["filter[platform]": platform, "filter[appVersionState]": "PREPARE_FOR_SUBMISSION"])
    if let found = id(items(editable).first) {
        try await call("PATCH", "/v1/appStoreVersions/\(found)",
                       body: ["type": "appStoreVersions", "id": found, "attributes": ["versionString": version]])
        return found
    }
    let (_, made) = try await call("POST", "/v1/appStoreVersions", body: [
        "type": "appStoreVersions", "attributes": ["platform": platform, "versionString": version],
        "relationships": ["app": ref("apps", appID)],
    ])
    guard let made = id(made["data"] as? JSON) else { fail("App Store Connect made no \(platform) version \(version)", 1) }
    return made
}

/// "What's New" on each of the version's localizations. A first version takes none (409): say so.
func setWhatsNew(_ versionID: String, _ platform: String) async throws {
    guard !whatsNew.isEmpty else { return }
    let (_, json) = try await call("GET", "/v1/appStoreVersions/\(versionID)/appStoreVersionLocalizations")
    for localization in items(json) {
        guard let lid = id(localization) else { continue }
        let (status, _) = try await call("PATCH", "/v1/appStoreVersionLocalizations/\(lid)", body: [
            "type": "appStoreVersionLocalizations", "id": lid, "attributes": ["whatsNew": whatsNew],
        ], allow: [409])
        if status == 409 { print("\(platform): App Store Connect takes no What's New for this version"); return }
    }
}

/// Add the version to an open review submission on the platform, or a new one, and submit it.
func submit(_ versionID: String, _ platform: String) async throws -> String {
    let (_, open) = try await call("GET", "/v1/reviewSubmissions",
                                   ["filter[app]": appID, "filter[platform]": platform, "filter[state]": "READY_FOR_REVIEW"])
    var submission = id(items(open).first)
    if submission == nil {
        let (_, made) = try await call("POST", "/v1/reviewSubmissions", body: [
            "type": "reviewSubmissions", "attributes": ["platform": platform],
            "relationships": ["app": ref("apps", appID)],
        ])
        submission = id(made["data"] as? JSON)
    }
    guard let submission else { fail("App Store Connect made no \(platform) review submission", 1) }
    // 409 is two answers. The version is already in the submission when its items include
    // this version: a run that stopped before it submitted. Any other 409 is a refusal.
    // Print App Store Connect's response and do not submit the empty review submission.
    let (status, data) = try await exchange("POST", "/v1/reviewSubmissionItems", body: [
        "type": "reviewSubmissionItems",
        "relationships": ["reviewSubmission": ref("reviewSubmissions", submission),
                          "appStoreVersion": ref("appStoreVersions", versionID)],
    ], allow: [409])
    if status == 409 {
        let (_, listed) = try await call("GET", "/v1/reviewSubmissions/\(submission)/items")
        if !submissionIncludes(listed, versionID) {
            fail(appleSaid("POST", "/v1/reviewSubmissionItems", status, data), 1)
        }
    }
    try await call("PATCH", "/v1/reviewSubmissions/\(submission)", body: [
        "type": "reviewSubmissions", "id": submission, "attributes": ["submitted": true],
    ])
    return submission
}

let deadline = Date().addingTimeInterval(waitMinutes * 60)
var builds: [String: (id: String, number: String)] = [:]
while true {
    for platform in platforms where builds[platform] == nil {
        builds[platform] = try await build(platform)
    }
    print("\(version): " + platforms.map { "\($0) \(builds[$0].map { "build \($0.number) VALID" } ?? "no VALID build")" }
        .joined(separator: ", "))
    if builds.count == platforms.count { break }
    if Date() >= deadline { exit(1) }
    try await Task.sleep(for: .seconds(60))
}

for platform in platforms {
    let build = builds[platform]!
    let versionID = try await appStoreVersion(platform)
    try await call("PATCH", "/v1/appStoreVersions/\(versionID)/relationships/build", body: ["type": "builds", "id": build.id])
    try await setWhatsNew(versionID, platform)
    let submission = try await submit(versionID, platform)
    print("\(platform) \(version) (\(build.number)): submitted for App Review, review submission \(submission)")
}
print(builds["IOS"]!.number)
