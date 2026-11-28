// swift-tools-version:6.0
import PackageDescription

let package = Package(
    name: "Calc",
    targets: [
        .target(name: "Calc"),
        .testTarget(name: "CalcXCTests", dependencies: ["Calc"]),
        .testTarget(name: "CalcSTTests", dependencies: ["Calc"]),
    ]
)
