/// The pictures of a message being written: those the server has, those on
/// their way to it, and those it did not take.
public struct Attachments: Equatable, Sendable {
    /// A picture the server has, by the id it goes with a message under.
    public struct Picture: Equatable, Sendable, Identifiable {
        public var id: String
        /// What it was called while it was on its way.
        public var key: Int
        public var name: String
    }

    public struct Pending: Equatable, Sendable, Identifiable {
        public var key: Int
        public var name: String
        public var id: Int { key }
    }

    public struct Failed: Equatable, Sendable, Identifiable {
        public var key: Int
        public var name: String
        public var message: String
        /// The picture is still here to be sent again.
        public var retriable: Bool
        public var id: Int { key }

        /// What is said of it: its name, unless the reason names it.
        public var line: String {
            message.contains(name) ? message : "\(name): \(message)"
        }
    }

    /// Why a picture is not taken while a turn runs.
    public static let locked = "images go with the next message"

    public private(set) var pictures: [Picture] = []
    public private(set) var pending: [Pending] = []
    public private(set) var failed: [Failed] = []
    private var counter = 0

    public init() {}

    /// The upload ids, as a message carries them.
    public var ids: [String] { pictures.map(\.id) }
    public var isUploading: Bool { !pending.isEmpty }
    public var isEmpty: Bool { pictures.isEmpty && pending.isEmpty && failed.isEmpty }

    /// A picture sets off to the server; the key names it until it is there.
    public mutating func begin(_ name: String) -> Int {
        counter += 1
        pending.append(Pending(key: counter, name: name))
        return counter
    }

    public mutating func finish(_ key: Int, as id: String) {
        guard let index = pending.firstIndex(where: { $0.key == key }) else { return }
        pictures.append(Picture(id: id, key: key, name: pending.remove(at: index).name))
    }

    public mutating func fail(_ key: Int, _ message: String) {
        guard let index = pending.firstIndex(where: { $0.key == key }) else { return }
        failed.append(Failed(key: key, name: pending.remove(at: index).name, message: message, retriable: true))
    }

    /// Says why something was not taken at all.
    @discardableResult
    public mutating func refuse(_ name: String, _ message: String) -> Int {
        counter += 1
        failed.append(Failed(key: counter, name: name, message: message, retriable: false))
        return counter
    }

    public mutating func remove(_ id: String) {
        pictures.removeAll { $0.id == id }
    }

    /// The pictures that went with a message are no longer waiting.
    public mutating func sent(_ ids: [String]) {
        pictures.removeAll { ids.contains($0.id) }
    }

    public mutating func dismiss(_ key: Int) {
        failed.removeAll { $0.key == key }
    }

    public mutating func clearFailures() {
        failed = []
    }
}
