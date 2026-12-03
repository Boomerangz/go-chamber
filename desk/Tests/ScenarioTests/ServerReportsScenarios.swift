import ChamberClient
import ChamberWire
import Foundation
import Testing

@Suite struct ServerReportsScenarios {
    @Test func readsDiagnosticsEchoAndHostMetricsFromTheConnectedServer() async throws {
        try await withServer { server in
            let client = APIClient(address: server.address)
            let report = try await client.diagnostics()
            #expect(report.goroutines > 0)
            #expect(report.heapBytes > 0)
            #expect(report.clis?.contains { $0.agent == .claude } == true)
            let latency = try await client.diagnosticsRoundTrip()
            #expect(latency >= .zero)
            let host = try await client.serverMetrics()
            #expect(host.cores > 0)
            #expect(host.memoryTotal > 0)
            #expect(host.load.count == 3)
        }
    }
}
