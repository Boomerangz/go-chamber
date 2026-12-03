import ChamberCore
import Testing

@Suite struct TerminalOutputTests {
    @Test func snapshotAndLiveFramesMustFormOneContinuousScreen() {
        var output = TerminalOutput()
        #expect(!{ output.live(endingAt: 2, count: 2) }())
        output.snapshot(position: 70, bytes: 5)
        #expect(!{ output.ready(at: 70) }())
        #expect(!{ output.snapshotChunk(at: 71, count: 3) }())
        #expect({ output.snapshotChunk(at: 70, count: 3) }())
        #expect(!{ output.snapshotChunk(at: 70, count: 3) }())
        #expect(!{ output.live(endingAt: 71, count: 1) }())
        #expect({ output.snapshotChunk(at: 70, count: 2) }())
        #expect(!{ output.ready(at: 71) }())
        #expect({ output.ready(at: 70) }())
        #expect(!{ output.live(endingAt: 73, count: 2) }())
        #expect({ output.live(endingAt: 72, count: 2) }())
        #expect(!{ output.snapshotChunk(at: 72, count: 1) }())
        output.snapshot(position: 89, bytes: 0)
        #expect({ output.ready(at: 89) }())
        #expect({ output.live(endingAt: 90, count: 1) }())
    }
}
