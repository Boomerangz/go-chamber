import Foundation

/// Any JSON value, for fields the server passes through untyped
/// (Go `json.RawMessage`: tool inputs, request payloads).
public enum JSONValue: Codable, Sendable, Hashable {
    case null
    case bool(Bool)
    case number(Double)
    case string(String)
    case array([JSONValue])
    case object([String: JSONValue])

    public init(from decoder: any Decoder) throws {
        let container = try decoder.singleValueContainer()
        if container.decodeNil() {
            self = .null
        } else if let value = try? container.decode(Bool.self) {
            self = .bool(value)
        } else if let value = try? container.decode(Double.self) {
            self = .number(value)
        } else if let value = try? container.decode(String.self) {
            self = .string(value)
        } else if let value = try? container.decode([JSONValue].self) {
            self = .array(value)
        } else {
            self = .object(try container.decode([String: JSONValue].self))
        }
    }

    public func encode(to encoder: any Encoder) throws {
        var container = encoder.singleValueContainer()
        switch self {
        case .null: try container.encodeNil()
        case .bool(let value): try container.encode(value)
        case .number(let value): try container.encode(value)
        case .string(let value): try container.encode(value)
        case .array(let value): try container.encode(value)
        case .object(let value): try container.encode(value)
        }
    }
}

/// Coders matching the server's JSON: Go writes times as RFC 3339 with up to
/// nine fractional digits, which Foundation's `.iso8601` strategy rejects.
public enum WireCoding {
    public static var decoder: JSONDecoder {
        let decoder = JSONDecoder()
        decoder.dateDecodingStrategy = .custom { decoder in
            let container = try decoder.singleValueContainer()
            let text = try container.decode(String.self)
            guard let date = parseTime(text) else {
                throw DecodingError.dataCorruptedError(
                    in: container, debugDescription: "not an RFC 3339 time: \(text)")
            }
            return date
        }
        return decoder
    }

    public static var encoder: JSONEncoder {
        let encoder = JSONEncoder()
        encoder.dateEncodingStrategy = .custom { date, encoder in
            var container = encoder.singleValueContainer()
            try container.encode(
                date.formatted(
                    .iso8601.year().month().day()
                        .time(includingFractionalSeconds: true).timeZone(separator: .omitted)))
        }
        return encoder
    }

    /// Parses RFC 3339 with any number of fractional digits.
    public static func parseTime(_ text: String) -> Date? {
        var whole = text
        var fraction = 0.0
        if let dot = text.firstIndex(of: ".") {
            let digitsEnd = text[dot...].dropFirst().firstIndex { !$0.isNumber } ?? text.endIndex
            let digits = text[text.index(after: dot)..<digitsEnd]
            guard !digits.isEmpty, let value = Double("0." + digits) else { return nil }
            fraction = value
            whole = String(text[..<dot] + text[digitsEnd...])
        }
        guard let base = try? Date(whole, strategy: .iso8601) else { return nil }
        return base.addingTimeInterval(fraction)
    }
}

/// Servers predating numbered protocols omitted the field from both handshakes.
extension Wire {
    public static let unversionedProtocol = 0
}

private enum HandshakeKey: String, CodingKey { case status, type, version, `protocol` }

extension Health {
    public init(from decoder: any Decoder) throws {
        let fields = try decoder.container(keyedBy: HandshakeKey.self)
        status = try fields.decode(String.self, forKey: .status)
        self.protocol =
            fields.contains(.protocol) ? try fields.decode(Int.self, forKey: .protocol) : Wire.unversionedProtocol
    }
}

extension ServerVersionFrame {
    public init(from decoder: any Decoder) throws {
        let fields = try decoder.container(keyedBy: HandshakeKey.self)
        type = try fields.decode(String.self, forKey: .type)
        version = try fields.decode(String.self, forKey: .version)
        self.protocol =
            fields.contains(.protocol) ? try fields.decode(Int.self, forKey: .protocol) : Wire.unversionedProtocol
    }
}
