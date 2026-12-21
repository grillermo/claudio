// swift-tools-version: 6.0
// Claudio's iOS app as a Swift package, built on the PC with xtool (see ios/README.md).
// ClaudioCore is plain Foundation + SwiftDagre (models, answer rules, DAG layout). Its tests run anywhere:
// on Linux, `CLAUDIO_CORE_ONLY=1 swift test` leaves out the SwiftUI target.
import PackageDescription

let coreOnly = Context.environment["CLAUDIO_CORE_ONLY"] != nil

var products: [Product] = []
var targets: [Target] = [
    .target(
        name: "ClaudioCore",
        dependencies: [
            .product(name: "SwiftDagre", package: "dagre-swift")
        ]
    ),
    .testTarget(name: "ClaudioCoreTests", dependencies: ["ClaudioCore"]),
]
if !coreOnly {
    products.append(.library(name: "Claudio", targets: ["Claudio"]))
    targets.append(.target(name: "Claudio", dependencies: ["ClaudioCore"]))
}

let package = Package(
    name: "Claudio",
    platforms: [.iOS(.v18), .macOS(.v15)],
    products: products,
    dependencies: [
        .package(path: "Packages/dagre-swift"),
    ],
    targets: targets
)
