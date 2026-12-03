import ChamberWire
import SwiftUI
import Testing

@testable import ChamberUI

@MainActor @Suite(.enabled(if: Snapshot.canRender)) struct ServerPanelTests {
    @Test func hostResourcesHaveUnitsAndProcessReadings() throws {
        let host = ServerMetrics(
            sampledAt: Date(timeIntervalSince1970: 0), cores: 4, cpuPercent: 24.5, memoryTotal: 8 << 30,
            memoryUsed: 3 << 30, load: [0.5, 0.3, 0.2], processesPartial: true)
        let processes = [ProcessMetrics(pid: 100, name: "go-chamber", cpuPercent: 2, memoryBytes: 64 << 20)]
        let result = try Snapshot.verify(
            HostResources(host: host, processes: processes, sortByMemory: .constant(false)), named: "server-resources",
            size: CGSize(width: 600, height: 320))
        #expect(result.matched, "\(result)")
    }
}
