// swift-tools-version: 6.2
import PackageDescription

// `AgentsKitCore` is everything the Mac and the phone share: the record, the JSON-RPC
// line protocol, the daemon's method names, and the client that speaks them over any
// transport. The daemon is Go (#1138); its Swift sources went in #1314, and the last of
// its server, ssh and store code with the `AgentsKit` target in #10525.
//
// Written as a string rather than `.macOS(.v27)`: this tools version has no `.v27`
// case and the enum form does not compile.
let package = Package(
    name: "AgentsKit",
    platforms: [.macOS("27.0"), .iOS("27.0")],
    products: [
        // The Mac and the phone link this one.
        .library(name: "AgentsKitCore", targets: ["AgentsKitCore"]),
        // The control plane's WebSocket (058): the tests dial and serve with it. Never
        // linked by the apps.
        .library(name: "ControlDial", targets: ["ControlDial"]),
    ],
    dependencies: [
        // The control plane's WebSocket (058): `ControlDial`, for the tests.
        // `swift-crypto` is not a dependency: its BoringSSL would be a second copy.
        .package(url: "https://github.com/apple/swift-nio.git", from: "2.80.0"),
        .package(url: "https://github.com/apple/swift-nio-ssl.git", from: "2.29.0"),
        .package(url: "https://github.com/apple/swift-nio-extras.git", exact: "1.35.4"),
        .package(url: "https://github.com/swiftlang/swift-subprocess.git", exact: "1.0.3"),
        .package(url: "https://github.com/apple/swift-system.git", from: "1.5.0"),
    ],
    targets: [
        .target(name: "AgentsKitCore", dependencies: [
            .product(name: "Subprocess", package: "swift-subprocess", condition: .when(platforms: [.macOS, .linux])),
            .product(name: "SystemPackage", package: "swift-system", condition: .when(platforms: [.linux])),
        ], swiftSettings: [.treatAllWarnings(as: .error)]),
        .target(
            name: "ControlDial",
            dependencies: [
                "AgentsKitCore",
                .product(name: "NIOCore", package: "swift-nio"),
                .product(name: "NIOPosix", package: "swift-nio"),
                .product(name: "NIOHTTP1", package: "swift-nio"),
                .product(name: "NIOWebSocket", package: "swift-nio"),
                .product(name: "NIOSSL", package: "swift-nio-ssl"),
                .product(name: "NIOExtras", package: "swift-nio-extras"),
            ]),
        // The tests are in four targets (#5630), so a build tool can select, run and cache
        // each one alone, and a change to one runs only it. `Support/` and `Fixtures/` are
        // in AgentsKitTests; each other target has links to them. A suite in `Support/`
        // runs in every target, so suites go in the targets' own folders.
        //
        // Unit: the model, the protocol and the client, with nothing outside this package.
        .testTarget(
            name: "AgentsKitTests",
            dependencies: ["AgentsKitCore"],
            exclude: ["Fixtures"],
            swiftSettings: [.treatAllWarnings(as: .error)]),
        // Repo: the suites that read files outside this package, so their inputs are the
        // repo's. What each reads (keep it in step with this target's inputs in
        // Tests/AgentsKitRepoTests/project.json, #5631):
        //   ConsistencyTests       App/Sources, Remote/Sources, Remote/Info.plist, Shared/UI,
        //                          Host/Sources, Host/Info.plist, project.yml
        //   ControlAgreementVectorTests  Web/test/vectors.json
        //   ControlPushTests       Go/internal/controlplane/apns/testdata/control-push.json
        //   DesignTokensTests      design/tokens.json, Shared/UI/{Paper,StateTint,TypeScale}.swift,
        //                          Packages/CodeText/Sources/CodeText/InkValues.swift, App, Remote
        //   EventCatalogueTests    Go/ (the hosts' sources, less tests and Go/wire)
        //   FrontMatterEditTests   .agents/workflows, project.yml
        //   LucideIconsTests       design/icons.json, Shared/UI (Icons.xcassets, LucideIcons.swift,
        //                          PaperIcon.swift, WorkingMarks.swift), App/Sources, Remote/Sources
        //   MarkdownBlockTests, MarkdownStreamTests  specs/
        //   OneGroupingTests       App/Sources, Remote/Sources
        //   PassageTests           README.md
        //   ToolbarLayoutLoopTests App/Sources, Shared/UI
        //   ToolsetTests           App/Resources/toolsets
        //   WebDistManifestTests   Web/ (its build's inputs and Web/dist)
        //   WireSchemaTests        Packages/Wire (schema, daemon, docs)
        //   GovernanceWordsTests, MachineBrowserTests, MessagesListTests, MultiplierTests,
        //   WebFixturesTests       Packages/Wire/schema, by WireSchemaTests' schema
        .testTarget(
            name: "AgentsKitRepoTests",
            dependencies: ["AgentsKitCore"],
            // project.json is Nx's: this target is a project of its own (#5631).
            exclude: ["Fixtures", "project.json"],
            swiftSettings: [.treatAllWarnings(as: .error)]),
        // Control: the control plane's link, sign-in and store, and replies that fail on it.
        .testTarget(
            name: "AgentsKitControlTests",
            dependencies: ["ControlDial", "AgentsKitCore",
                           // A proxy and a server of the tests' own, for the dial (#2177).
                           .product(name: "NIOCore", package: "swift-nio"),
                           .product(name: "NIOPosix", package: "swift-nio")],
            exclude: ["Fixtures"],
            swiftSettings: [.treatAllWarnings(as: .error)]),
        // Integration: real sockets and processes, and the live tests.
        .testTarget(
            name: "AgentsKitIntegrationTests",
            dependencies: ["ControlDial", "AgentsKitCore",
                           .product(name: "NIOCore", package: "swift-nio"),
                           .product(name: "NIOPosix", package: "swift-nio")],
            exclude: ["Fixtures"],
            swiftSettings: [.treatAllWarnings(as: .error)]),
    ]
)
