import Testing

@testable import ChamberCore

// Ported from web/src/lib/chat-cache.test.ts.

@Suite struct RecentValues {
    @Test func keepsWhatWasPut() {
        var recent = Recent<String, Int>(limit: 2)
        recent.put(1, for: "a")
        #expect(recent["a"] == 1)
        #expect(recent["b"] == nil)
    }

    @Test func dropsTheOldestBeyondItsLimit() {
        var recent = Recent<String, Int>(limit: 2)
        recent.put(1, for: "a")
        recent.put(2, for: "b")
        recent.put(3, for: "c")
        #expect(recent["a"] == nil)
        #expect(recent["b"] == 2)
        #expect(recent["c"] == 3)
    }

    @Test func puttingAgainMakesAValueTheNewest() {
        var recent = Recent<String, Int>(limit: 2)
        recent.put(1, for: "a")
        recent.put(2, for: "b")
        recent.put(10, for: "a")
        recent.put(3, for: "c")
        #expect(recent["a"] == 10)
        #expect(recent["b"] == nil)
    }

    @Test func forgetsAValueOnRequest() {
        var recent = Recent<String, Int>(limit: 2)
        recent.put(1, for: "a")
        recent.remove("a")
        #expect(recent["a"] == nil)
        recent.put(2, for: "b")
        recent.put(3, for: "c")
        #expect(recent["b"] == 2)
    }
}
