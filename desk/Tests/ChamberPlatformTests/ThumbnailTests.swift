import CoreGraphics
import Foundation
import ImageIO
import Testing

@testable import ChamberPlatform

// A sent picture is megabytes; what the transcript shows of it is 120 points.

private func png(width: Int, height: Int) throws -> Data {
    let space = CGColorSpaceCreateDeviceRGB()
    let context = try #require(
        CGContext(
            data: nil, width: width, height: height, bitsPerComponent: 8, bytesPerRow: 0, space: space,
            bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue))
    context.setFillColor(CGColor(red: 0.2, green: 0.4, blue: 0.8, alpha: 1))
    context.fill(CGRect(x: 0, y: 0, width: width, height: height))
    let image = try #require(context.makeImage())
    let data = NSMutableData()
    let destination = try #require(CGImageDestinationCreateWithData(data, "public.png" as CFString, 1, nil))
    CGImageDestinationAddImage(destination, image, nil)
    try #require(CGImageDestinationFinalize(destination))
    return data as Data
}

private func size(of data: Data) throws -> (Int, Int) {
    let source = try #require(CGImageSourceCreateWithData(data as CFData, nil))
    let image = try #require(CGImageSourceCreateImageAtIndex(source, 0, nil))
    return (image.width, image.height)
}

@Suite struct ShrinkingAPicture {
    @Test func aLargePictureIsMadeSmallInItsShape() throws {
        let small = try #require(Thumbnail.shrink(try png(width: 1600, height: 1000), side: 480))
        let (width, height) = try size(of: small)
        #expect(width == 480)
        #expect(height == 300)
    }

    @Test func aSmallPictureKeepsItsSize() throws {
        let small = try #require(Thumbnail.shrink(try png(width: 40, height: 30), side: 480))
        let (width, height) = try size(of: small)
        #expect(width == 40)
        #expect(height == 30)
    }

    @Test func whatIsNoPictureGivesNothing() {
        #expect(Thumbnail.shrink(Data("just words".utf8), side: 480) == nil)
        #expect(Thumbnail.shrink(Data(), side: 480) == nil)
    }
}
