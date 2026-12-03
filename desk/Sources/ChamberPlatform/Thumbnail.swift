import Foundation
import ImageIO

/// Makes the small picture the transcript shows out of the one that was
/// sent.
public enum Thumbnail {
    /// Twice the 120 points a picture is set at on a screen of two pixels
    /// a point, and twice that again: sharp, and still a few dozen kilobytes.
    public static let side = 480

    /// The picture no larger than side pixels either way, as PNG, turned
    /// the way its camera held it. Nothing of what is no picture.
    public static func shrink(_ data: Data, side: Int = Thumbnail.side) -> Data? {
        guard let source = CGImageSourceCreateWithData(data as CFData, nil), CGImageSourceGetCount(source) > 0 else {
            return nil
        }
        let options: [CFString: Any] = [
            kCGImageSourceCreateThumbnailFromImageAlways: true,
            kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceThumbnailMaxPixelSize: side,
        ]
        guard let small = CGImageSourceCreateThumbnailAtIndex(source, 0, options as CFDictionary) else { return nil }
        let out = NSMutableData()
        guard let destination = CGImageDestinationCreateWithData(out, "public.png" as CFString, 1, nil) else {
            return nil
        }
        CGImageDestinationAddImage(destination, small, nil)
        return CGImageDestinationFinalize(destination) ? out as Data : nil
    }
}
