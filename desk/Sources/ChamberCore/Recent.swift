/// The last few values put, by key: the oldest falls out beyond the limit.
public struct Recent<Key: Hashable & Sendable, Value: Sendable>: Sendable {
    private let limit: Int
    private var values: [Key: Value] = [:]
    /// The keys, oldest first.
    private var order: [Key] = []

    public init(limit: Int) {
        self.limit = limit
    }

    public subscript(key: Key) -> Value? { values[key] }

    /// Stores the value as the newest.
    public mutating func put(_ value: Value, for key: Key) {
        remove(key)
        values[key] = value
        order.append(key)
        while order.count > limit { values[order.removeFirst()] = nil }
    }

    public mutating func remove(_ key: Key) {
        guard values.removeValue(forKey: key) != nil else { return }
        order.removeAll { $0 == key }
    }
}
