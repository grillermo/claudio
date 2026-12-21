// swift-tools-version: 5.9
// Vendored from https://github.com/lukilabs/dagre-swift (tag 0.1.0, MIT)
// with a minimal Linux lock fallback in Acyclic.swift and GraphUtil.swift.

import PackageDescription

let package = Package(
    name: "SwiftDagre",
    platforms: [
        .iOS(.v15),
        .macOS(.v12),
        .macCatalyst(.v15)
    ],
    products: [
        .library(name: "SwiftDagre", targets: ["SwiftDagre"]),
    ],
    targets: [
        .target(name: "SwiftDagre"),
    ]
)
