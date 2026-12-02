import Foundation
import Testing

@testable import ChamberWire

/// internal/wire/testdata, written by the Go server's own types.
private let goldens = URL(filePath: #filePath)
    .deletingLastPathComponent()  // ChamberWireTests
    .deletingLastPathComponent()  // Tests
    .deletingLastPathComponent()  // desk
    .deletingLastPathComponent()  // repository root
    .appending(path: "internal/wire/testdata")

private func goldenNames() throws -> [String] {
    try FileManager.default.contentsOfDirectory(atPath: goldens.path())
        .filter { $0.hasSuffix(".json") }
        .map { String($0.dropLast(".json".count)) }
        .sorted()
}

@Test func everyGoldenHasAGeneratedType() throws {
    let names = try goldenNames()
    #expect(!names.isEmpty)
    #expect(Set(names) == Set(publishedGoldens.keys))
}

@Test(arguments: try goldenNames())
func goldenDecodesAndRoundTrips(name: String) throws {
    let type = try #require(publishedGoldens[name], "no Swift type for \(name).json")
    let data = try Data(contentsOf: goldens.appending(path: name + ".json"))
    try roundTrip(type, data)
}

/// Decodes the server's JSON, writes it back and decodes that again: the
/// client reads every field the server sends and sends what it reads. Times
/// lose digits below a millisecond on the first pass (Foundation's limit),
/// so the check is that a second pass changes nothing.
private func roundTrip<T: Codable & Equatable>(_: T.Type, _ data: Data) throws {
    let decoded = try WireCoding.decoder.decode(T.self, from: data)
    let once = try WireCoding.decoder.decode(T.self, from: WireCoding.encoder.encode(decoded))
    let twice = try WireCoding.decoder.decode(T.self, from: WireCoding.encoder.encode(once))
    #expect(once == twice)
    // Nothing the server sent was dropped on the way through.
    let sent = try JSONSerialization.jsonObject(with: data) as? [String: Any]
    let kept = try JSONSerialization.jsonObject(with: WireCoding.encoder.encode(decoded)) as? [String: Any]
    #expect(Set(sent?.keys ?? [:].keys) == Set(kept?.keys ?? [:].keys))
}

@Test func unknownEnumValuesSurvive() throws {
    let json = Data(#"{"seq":1,"sessionId":"s","type":"from.the.future"}"#.utf8)
    let event = try WireCoding.decoder.decode(Event.self, from: json)
    #expect(event.type == .unknown("from.the.future"))
    let back = try JSONSerialization.jsonObject(with: WireCoding.encoder.encode(event)) as? [String: Any]
    #expect(back?["type"] as? String == "from.the.future")
}

@Test(arguments: [
    ("2026-01-02T03:04:05Z", 0.0),
    ("2026-01-02T03:04:05.5Z", 0.5),
    ("2026-01-02T03:04:05.123456789Z", 0.123456789),
    ("2026-01-02T06:04:05.25+03:00", 0.25),
])
func timesParseWithAnyFraction(text: String, fraction: Double) throws {
    let date = try #require(WireCoding.parseTime(text))
    let base = try #require(WireCoding.parseTime("2026-01-02T03:04:05Z"))
    #expect(abs(date.timeIntervalSince(base) - fraction) < 1e-6)
}

@Test func timesSurviveTheClientToTheMillisecond() throws {
    let sent = try #require(WireCoding.parseTime("2026-01-02T03:04:05.123456789Z"))
    let json = try WireCoding.encoder.encode([sent])
    let back = try WireCoding.decoder.decode([Date].self, from: json)
    #expect(abs(back[0].timeIntervalSince(sent)) < 0.001)
}

@Test func malformedTimesAreRejected() {
    #expect(WireCoding.parseTime("yesterday") == nil)
    #expect(WireCoding.parseTime("2026-01-02T03:04:05.Z") == nil)
}

@Test func jsonValueKeepsShape() throws {
    let json = Data(#"{"a":[1,true,null,"x",{"b":2.5}]}"#.utf8)
    let value = try JSONDecoder().decode(JSONValue.self, from: json)
    #expect(
        value == .object(["a": .array([.number(1), .bool(true), .null, .string("x"), .object(["b": .number(2.5)])])]))
    let back = try JSONDecoder().decode(JSONValue.self, from: JSONEncoder().encode(value))
    #expect(back == value)
}
