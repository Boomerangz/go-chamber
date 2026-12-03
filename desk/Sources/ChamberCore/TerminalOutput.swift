/// A v2 screen snapshot is followed by ordered output deltas. A gap must
/// trigger a fresh snapshot before any more bytes reach the emulator.
public struct TerminalOutput: Sendable {
    private var position: UInt64 = 0
    private var remaining: UInt64?
    public private(set) var isReady = false

    public init() {}

    public mutating func snapshot(position: UInt64, bytes: UInt64) {
        self.position = position
        remaining = bytes
        isReady = false
    }

    public mutating func snapshotChunk(at offset: UInt64, count: Int) -> Bool {
        guard let remaining, position == offset, let length = UInt64(exactly: count), length <= remaining else {
            return false
        }
        self.remaining = remaining - length
        return true
    }

    public mutating func ready(at offset: UInt64) -> Bool {
        guard remaining == 0, offset == position else { return false }
        remaining = nil
        isReady = true
        return true
    }

    public mutating func live(endingAt offset: UInt64, count: Int) -> Bool {
        guard isReady, offset >= position, offset - position == UInt64(exactly: count) else { return false }
        position = offset
        return true
    }
}
