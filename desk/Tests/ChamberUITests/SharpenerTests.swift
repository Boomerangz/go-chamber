import AppKit
import SwiftUI
import Testing

@testable import ChamberUI

/// A layer of the kind SwiftUI draws words into, by its name.
private final class FakeCGDrawingLayer: CALayer {}

/// What SwiftUI draws, under a zoom: a scale effect enlarges the picture of
/// a layer, so the layer is drawn anew with as many dots as it is shown by.
@MainActor @Suite struct WhatSwiftUIDrawsUnderZoom {
    private func scaled(_ scale: CGFloat) -> CALayer {
        let layer = CALayer()
        layer.setAffineTransform(CGAffineTransform(scaleX: scale, y: scale))
        return layer
    }

    private func drawn(_ size: CGSize = CGSize(width: 100, height: 20)) -> CALayer {
        let layer = FakeCGDrawingLayer()
        layer.bounds = CGRect(origin: .zero, size: size)
        return layer
    }

    @Test func aDrawnLayerTakesTheDotsItIsShownBy() {
        let root = CALayer()
        let zoom = scaled(2)
        let words = drawn()
        // A view of AppKit's is scaled back: what is in it is at its own size.
        let back = scaled(0.5)
        let level = drawn()
        let beside = drawn()
        // A picture is not drawn by its layer: asked to draw, it would be lost.
        let picture = CALayer()
        root.addSublayer(zoom)
        root.addSublayer(beside)
        zoom.addSublayer(words)
        zoom.addSublayer(back)
        zoom.addSublayer(picture)
        back.addSublayer(level)

        #expect(Sharpener.sharpen(root, dots: 1) == 1)
        #expect(words.contentsScale == 2)
        #expect(level.contentsScale == 1)
        #expect(beside.contentsScale == 1)
        #expect(picture.contentsScale == 1)
        // Nothing is drawn twice for one size.
        #expect(Sharpener.sharpen(root, dots: 1) == 0)

        // The zoom taken off, it is drawn by the screen's own dots again.
        zoom.setAffineTransform(.identity)
        back.setAffineTransform(.identity)
        #expect(Sharpener.sharpen(root, dots: 1) == 1)
        #expect(words.contentsScale == 1)
    }

    @Test func theDotsOfTheScreenAreCounted() {
        let root = CALayer()
        let zoom = scaled(1.5)
        let words = drawn()
        root.addSublayer(zoom)
        zoom.addSublayer(words)
        Sharpener.sharpen(root, dots: 2)
        #expect(words.contentsScale == 3)
    }

    @Test func aSmallerInterfaceIsDrawnWithFewerDots() {
        let root = CALayer()
        let zoom = scaled(0.75)
        let words = drawn()
        root.addSublayer(zoom)
        zoom.addSublayer(words)
        Sharpener.sharpen(root, dots: 1)
        #expect(words.contentsScale == 0.75)
    }

    // A zoom in between two steps takes the next: a little too sharp, never soft.
    @Test func dotsComeInQuarters() {
        let root = CALayer()
        let zoom = scaled(1.1)
        let words = drawn()
        root.addSublayer(zoom)
        zoom.addSublayer(words)
        Sharpener.sharpen(root, dots: 1)
        #expect(words.contentsScale == 1.25)
    }

    @Test func aLargeLayerIsNotGivenMoreDotsThanMemoryAllows() {
        let root = CALayer()
        let zoom = scaled(2)
        let page = drawn(CGSize(width: 3000, height: 400))
        root.addSublayer(zoom)
        zoom.addSublayer(page)
        Sharpener.sharpen(root, dots: 1)
        #expect(page.contentsScale > 1)
        #expect(page.contentsScale * 3000 <= Sharpener.side)
        // Never fewer than the screen's own.
        let huge = drawn(CGSize(width: 9000, height: 400))
        zoom.addSublayer(huge)
        Sharpener.sharpen(root, dots: 1)
        #expect(huge.contentsScale == 1)
    }

    // The layers are told apart by a name of SwiftUI's own: if it is ever
    // changed, this says so, and the zoom is soft again until it is followed.
    @Test func theWordsSwiftUIDrawsAreAmongTheLayersSharpened() throws {
        let hosting = NSHostingView(
            rootView: Text("Agents").font(.system(size: 13)).padding().zoomed(2).frame(width: 300, height: 120))
        let window = NSWindow(
            contentRect: NSRect(x: 0, y: 0, width: 300, height: 120), styleMask: [.borderless], backing: .buffered,
            defer: true)
        window.contentView = hosting
        hosting.layoutSubtreeIfNeeded()
        window.displayIfNeeded()
        let root = try #require(window.contentView?.layer)
        #expect(Sharpener.sharpen(root, dots: 1) >= 1)
    }
}
