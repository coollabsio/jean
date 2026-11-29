This is swift-rs 1.0.7 with the unreleased Xcode 27 iOS-simulator fix from
https://github.com/Brendonovich/swift-rs (master).

On Xcode 27, `swift build --arch arm64` plus `-Xswiftc -target <ios-sim>`
compiles the package against the macOS SDK. That fails with
`CSIdentityBase.h file not found` while scanning AppKit. The fix is to pass
`--triple arm64-apple-ios15.0-simulator` instead, locate
`out/Products/Debug-iphonesimulator/libTauri.a`, and globalize `@_cdecl`
symbols that Xcode 27's SwiftPM internalizes.

Remove this path patch when a swift-rs release includes the same behavior.
