import ChamberWire

/// How far a picture of a message got on its way to the window.
public enum PictureState: Equatable, Sendable {
    case waiting
    case ready
    case failed
}

/// A picture the owner sent with a message.
public struct TranscriptPicture: Equatable, Sendable {
    /// The name the server keeps it under.
    public var id: String
    public var state: PictureState

    public init(id: String, state: PictureState) {
        self.id = id
        self.state = state
    }
}

/// How large something is set, in points.
public struct PictureSize: Equatable, Sendable {
    public var width: Double
    public var height: Double

    public init(width: Double, height: Double) {
        self.width = width
        self.height = height
    }
}

/// The place a sent picture takes under its message.
public enum PictureFrame {
    /// No picture is set wider or taller.
    public static let side = 120.0
    /// Nor smaller: it has to be pressed.
    public static let least = 24.0
    /// The box of a picture that is not here yet.
    public static let waiting = PictureSize(width: 120, height: 90)

    /// The box of a picture of this size: as wide as the picture up to the
    /// side, and as tall as that makes it. One taller than the box is cut.
    public static func thumb(width: Double, height: Double) -> PictureSize {
        guard width > 0, height > 0 else { return waiting }
        let wide = min(side, width)
        let tall = (height * wide / width).rounded()
        return PictureSize(width: max(least, wide), height: max(least, min(side, tall)))
    }
}

extension ChatState {
    /// The pictures the owner sent, in the order they were said.
    public var pictures: [String] {
        var seen: Set<String> = []
        var all: [String] = []
        for id in order {
            guard let item = items[id], item.kind == .userMessage, let images = item.images else { continue }
            for image in images where seen.insert(image).inserted { all.append(image) }
        }
        return all
    }
}
