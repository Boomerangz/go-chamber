import ChamberVM
import ChamberWire
import Foundation
import Testing

@MainActor @Test func aFailedServerSampleKeepsThePreviousReadableProcesses() async throws {
    let source = ReportsStub()
    let model = ServerReportsModel(source: source)
    await model.sample(.monitor)
    #expect(model.processes.map(\.name) == ["Busy", "Large"])
    model.sortByMemory = true
    #expect(model.processes.map(\.name) == ["Large", "Busy"])
    source.fails = true
    await model.sample(.monitor)
    #expect(model.hostFailure != nil)
    #expect(model.processes.count == 2)
    await model.sample(.diagnostics)
    #expect(model.diagnostics?.goroutines == 3)
    #expect(model.echoFailure != nil)
    #expect(model.httpTime != nil)
}

@MainActor private final class ReportsStub: ServerReportsSource {
    var fails = false
    func serverMetrics() async throws -> ServerMetrics {
        if fails { throw URLError(.notConnectedToInternet) }
        return ServerMetrics(
            sampledAt: Date(), cores: 2, memoryTotal: 100, memoryUsed: 40, load: [1, 2, 3],
            processes: [
                ProcessMetrics(pid: 2, name: "Large", cpuPercent: 1, memoryBytes: 100),
                ProcessMetrics(pid: 1, name: "Busy", cpuPercent: 50, memoryBytes: 20),
            ], processesPartial: false)
    }
    func diagnostics() async throws -> Diagnostics {
        Diagnostics(
            uptimeSeconds: 100, goroutines: 3, heapBytes: 100,
            events: DeliveryStats(
                published: 0, persistCalls: 0, persistErrors: 0, persistMeanMs: 0, persistMaxMs: 0, lockWaitMeanMs: 0,
                lockWaitMaxMs: 0))
    }
    func diagnosticsRoundTrip() async throws -> Duration { throw URLError(.timedOut) }
}
