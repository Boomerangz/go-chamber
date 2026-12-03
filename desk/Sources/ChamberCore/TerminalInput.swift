import Foundation

/// Unconfirmed keystrokes of one terminal pane. A socket can be replaced
/// while the pane remains open. Only the server knows how many bytes the
/// shell actually received before a disconnect.
public struct TerminalInput: Sendable {
    public struct Chunk: Sendable, Equatable {
        public let epoch: UInt64
        public let offset: UInt64
        public let bytes: Data
    }

    public private(set) var owner = false
    public private(set) var uncertain = false
    public private(set) var epoch: UInt64 = 0
    private var run: String?
    private var connected = false
    private var confirmed: UInt64 = 0
    private var sentThrough: UInt64 = 0
    private var pending = Data()
    public var pendingCount: Int { pending.count }

    public init() {}

    public mutating func disconnected() {
        connected = false
    }

    public mutating func hello(run: String, epoch: UInt64, written: UInt64, owner: Bool, uncertain: Bool) {
        if self.run != run {
            self = TerminalInput()
            self.run = run
        }
        connected = true
        update(epoch: epoch, written: written, owner: owner, uncertain: uncertain)
        sentThrough = confirmed
    }

    public mutating func update(epoch: UInt64, written: UInt64, owner: Bool, uncertain: Bool) {
        guard epoch >= self.epoch else { return }
        if epoch != self.epoch || !owner || uncertain {
            pending.removeAll()
            sentThrough = written
        } else {
            guard written >= confirmed else { return }
            let prefix = min(written - confirmed, UInt64(pending.count))
            pending.removeFirst(Int(prefix))
        }
        self.epoch = epoch
        self.owner = owner
        self.uncertain = uncertain
        confirmed = written
    }

    public mutating func append(_ bytes: Data) -> Bool {
        guard owner, !uncertain, bytes.count <= 65536 - pending.count else { return false }
        pending.append(bytes)
        return true
    }

    public mutating func next() -> Chunk? {
        guard connected, owner, !uncertain, sentThrough <= confirmed, !pending.isEmpty else { return nil }
        let bytes = Data(pending.prefix(16384 - 17))
        let (end, overflow) = confirmed.addingReportingOverflow(UInt64(bytes.count))
        guard !overflow else { return nil }
        sentThrough = end
        return Chunk(epoch: epoch, offset: confirmed, bytes: bytes)
    }
}
