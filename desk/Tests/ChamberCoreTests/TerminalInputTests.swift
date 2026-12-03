import ChamberCore
import Foundation
import Testing

@Suite struct TerminalInputTests {
    @Test func reconnectSendsOnlyTheUnconfirmedSuffix() throws {
        var input = TerminalInput()
        #expect(!{ input.append(Data([0])) }())
        input.hello(run: "A", epoch: 1, written: 0, owner: true, uncertain: false)
        #expect({ input.append(Data([1, 2, 3, 4])) }())
        let first = try #require({ input.next() }())
        #expect(first.offset == 0)
        #expect(first.bytes == Data([1, 2, 3, 4]))
        #expect({ input.next() }() == nil)
        input.disconnected()
        #expect({ input.next() }() == nil)
        input.hello(run: "A", epoch: 1, written: 2, owner: true, uncertain: false)
        let suffix = try #require({ input.next() }())
        #expect(suffix.offset == 2)
        #expect(suffix.bytes == Data([3, 4]))
        input.update(epoch: 1, written: 4, owner: true, uncertain: false)
        #expect(input.pendingCount == 0)
    }

    @Test func aNewRunOwnerOrUncertainWriteDiscardsPendingKeystrokes() {
        var input = TerminalInput()
        input.hello(run: "A", epoch: 2, written: 0, owner: true, uncertain: false)
        #expect({ input.append(Data([1])) }())
        input.hello(run: "B", epoch: 1, written: 0, owner: true, uncertain: false)
        #expect({ input.next() }() == nil)
        #expect({ input.append(Data([2])) }())
        input.update(epoch: 2, written: 0, owner: false, uncertain: false)
        #expect(input.pendingCount == 0)
        #expect(!{ input.append(Data([3])) }())
        input.update(epoch: 3, written: 0, owner: true, uncertain: false)
        #expect({ input.append(Data([4])) }())
        input.update(epoch: 3, written: 0, owner: true, uncertain: true)
        #expect(input.pendingCount == 0)
        #expect(!{ input.append(Data([5])) }())
        input.update(epoch: 2, written: 0, owner: true, uncertain: false)
        #expect(!{ input.append(Data([6])) }())
    }

    @Test func boundedInputSplitsAtFrameBoundariesAndWaitsForTheWholeFrameAck() throws {
        var input = TerminalInput()
        input.hello(run: "A", epoch: 1, written: 0, owner: true, uncertain: false)
        #expect({ input.append(Data(repeating: 1, count: 65536)) }())
        #expect(!{ input.append(Data([2])) }())
        let frame = try #require({ input.next() }())
        #expect(frame.bytes.count == 16384 - 17)
        input.update(epoch: 1, written: 4, owner: true, uncertain: false)
        #expect({ input.next() }() == nil)
        input.update(epoch: 1, written: UInt64(frame.bytes.count), owner: true, uncertain: false)
        let second = try #require({ input.next() }())
        #expect(second.offset == UInt64(frame.bytes.count))
    }
}
