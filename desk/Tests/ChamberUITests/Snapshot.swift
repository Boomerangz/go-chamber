import AppKit
import SwiftUI

@testable import ChamberUI

/// Snapshots of views without a window: a view is drawn into a bitmap at a
/// fixed size, scale and appearance and compared with a PNG kept beside the
/// tests. SNAPSHOT_RECORD=1 rewrites the references; a missing one is
/// recorded. A mismatch leaves "<name>.failed.png" to look at.
@MainActor
enum Snapshot {
    struct Verdict: CustomStringConvertible {
        var matched: Bool
        var differing: Int
        var largestDelta: Int
        var recorded = false

        var description: String {
            recorded
                ? "recorded a new reference"
                : "\(matched ? "match" : "MISMATCH"): \(differing) px differ, largest channel delta \(largestDelta)"
        }
    }

    /// Drawing needs a login session with a window server; a bare SSH shell
    /// has none.
    nonisolated static let canRender = CGSessionCopyCurrentDictionary() != nil

    /// With a mouse plugged in the system gives scrollers a gutter of their
    /// own, 17pt off the width of whatever scrolls, and it tells a process
    /// so a moment after it starts: the first picture of a run would differ
    /// from the rest, and all of them from a Mac with a trackpad alone.
    /// Said once for this process, in defaults that are never written out.
    static let scrollersOverlaid: Void = {
        var said = UserDefaults.standard.volatileDomain(forName: UserDefaults.argumentDomain)
        said["AppleShowScrollBars"] = "WhenScrolling"
        UserDefaults.standard.setVolatileDomain(said, forName: UserDefaults.argumentDomain)
    }()

    nonisolated static let folder = URL(filePath: #filePath).deletingLastPathComponent().appending(
        path: "__Snapshots__")

    /// Compares a SwiftUI view with the reference of that name, in the given
    /// appearance.
    static func verify(
        _ view: some View, named name: String, size: CGSize, dark: Bool = false, tolerance: Int = 2,
        allowedFraction: Double = 0
    ) throws -> Verdict {
        let hosting = NSHostingView(rootView: view.frame(width: size.width, height: size.height))
        let actual = render(hosting, size: size, appearance: dark ? .darkAqua : .aqua)
        return try compare(actual, named: name, tolerance: tolerance, allowedFraction: allowedFraction)
    }

    static func verifyTranscript(_ view: some View, named name: String, size: CGSize, dark: Bool = false) async throws
        -> Verdict
    {
        let hosting = NSHostingView(rootView: view.frame(width: size.width, height: size.height))
        let appearance: NSAppearance.Name = dark ? .darkAqua : .aqua
        _ = scrollersOverlaid
        hosting.appearance = NSAppearance(named: appearance)
        hosting.frame = NSRect(origin: .zero, size: size)
        hosting.layoutSubtreeIfNeeded()
        func settle(_ view: NSView) async {
            if let transcript = view as? TranscriptDocumentView { await transcript.colours.settle() }
            if let prose = view as? ProseHolder { await prose.colours.settle() }
            for child in view.subviews { await settle(child) }
        }
        await settle(hosting)
        return try compare(
            render(hosting, size: size, appearance: appearance), named: name, tolerance: 2, allowedFraction: 0)
    }

    private static func compare(_ actual: NSBitmapImageRep, named name: String, tolerance: Int, allowedFraction: Double)
        throws -> Verdict
    {
        let png = actual.representation(using: .png, properties: [:])!
        let reference = folder.appending(path: "\(name).png")
        let failed = folder.appending(path: "\(name).failed.png")
        try? FileManager.default.removeItem(at: failed)
        let recording = ProcessInfo.processInfo.environment["SNAPSHOT_RECORD"] == "1"
        if recording || !FileManager.default.fileExists(atPath: reference.path()) {
            try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
            try png.write(to: reference)
            return Verdict(matched: true, differing: 0, largestDelta: 0, recorded: true)
        }
        // Both pictures are read back from PNG, so they are decoded alike.
        guard let drawn = pixels(of: png), let expected = pixels(of: try Data(contentsOf: reference)),
            drawn.width == expected.width, drawn.height == expected.height
        else {
            try? png.write(to: failed)
            return Verdict(matched: false, differing: -1, largestDelta: 255)
        }
        let verdict = compare(drawn.bytes, expected.bytes, tolerance: tolerance, allowedFraction: allowedFraction)
        if !verdict.matched { try? png.write(to: failed) }
        return verdict
    }

    static func render(_ view: NSView, size: CGSize, scale: CGFloat = 2, appearance: NSAppearance.Name)
        -> NSBitmapImageRep
    {
        _ = scrollersOverlaid
        let look = NSAppearance(named: appearance)!
        view.appearance = look
        view.frame = NSRect(origin: .zero, size: size)
        view.layoutSubtreeIfNeeded()
        let bitmap = NSBitmapImageRep(
            bitmapDataPlanes: nil, pixelsWide: Int(size.width * scale), pixelsHigh: Int(size.height * scale),
            bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB,
            bytesPerRow: 0, bitsPerPixel: 32)!
        bitmap.size = size
        look.performAsCurrentDrawingAppearance {
            view.cacheDisplay(in: view.bounds, to: bitmap)
        }
        return bitmap
    }

    /// The picture as RGBA bytes, row after row.
    static func pixels(of png: Data) -> (bytes: [UInt8], width: Int, height: Int)? {
        guard let image = NSBitmapImageRep(data: png)?.cgImage else { return nil }
        let (width, height) = (image.width, image.height)
        var bytes = [UInt8](repeating: 0, count: width * height * 4)
        let drawn = bytes.withUnsafeMutableBytes { buffer in
            guard
                let context = CGContext(
                    data: buffer.baseAddress, width: width, height: height, bitsPerComponent: 8,
                    bytesPerRow: width * 4, space: CGColorSpaceCreateDeviceRGB(),
                    bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)
            else { return false }
            context.draw(image, in: CGRect(x: 0, y: 0, width: width, height: height))
            return true
        }
        return drawn ? (bytes, width, height) : nil
    }

    /// A pixel differs when any of its channels moved by more than tolerance.
    static func compare(_ actual: [UInt8], _ expected: [UInt8], tolerance: Int, allowedFraction: Double) -> Verdict {
        // The usual case, and a fast one: nothing moved at all.
        if actual == expected { return Verdict(matched: true, differing: 0, largestDelta: 0) }
        var differing = 0
        var largest = 0
        for pixel in stride(from: 0, to: actual.count, by: 4) {
            var delta = 0
            for channel in pixel..<pixel + 4 {
                delta = max(delta, abs(Int(actual[channel]) - Int(expected[channel])))
            }
            largest = max(largest, delta)
            if delta > tolerance { differing += 1 }
        }
        let fraction = Double(differing) / Double(actual.count / 4)
        return Verdict(matched: fraction <= allowedFraction, differing: differing, largestDelta: largest)
    }
}
