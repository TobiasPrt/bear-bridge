// swift-tools-version:5.10
import PackageDescription

// The app. build.sh turns it into bear-bridge.app; there is no Xcode project.
let package = Package(
    name: "BearBridge",
    platforms: [.macOS("15.0")],
    targets: [
        .executableTarget(name: "BearBridge", path: "Sources/BearBridge"),
        .testTarget(name: "BearBridgeTests", dependencies: ["BearBridge"], path: "Tests/BearBridgeTests"),
    ]
)
