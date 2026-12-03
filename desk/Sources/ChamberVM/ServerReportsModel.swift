import ChamberWire
import Foundation
import Observation

public protocol ServerReportsSource: Sendable {
    func diagnostics() async throws -> Diagnostics
    func serverMetrics() async throws -> ServerMetrics
    func diagnosticsRoundTrip() async throws -> Duration
}

public enum ServerReport: String, Identifiable, Sendable {
    case diagnostics = "Diagnostics"
    case monitor = "Server Monitor"
    public var id: Self { self }
}

@MainActor @Observable public final class ServerReportsModel {
    public var presented: ServerReport?
    public private(set) var diagnostics: Diagnostics?
    public private(set) var host: ServerMetrics?
    public private(set) var httpTime: Duration?
    public private(set) var echoTime: Duration?
    public private(set) var httpFailure: String?
    public private(set) var echoFailure: String?
    public private(set) var hostFailure: String?
    public var sortByMemory = false
    @ObservationIgnored private let source: any ServerReportsSource
    @ObservationIgnored private var generations: [ServerReport: Int] = [:]

    public init(source: any ServerReportsSource) { self.source = source }

    public var processes: [ProcessMetrics] {
        Array(
            (host?.processes ?? []).sorted { left, right in
                if sortByMemory {
                    if left.memoryBytes != right.memoryBytes { return left.memoryBytes > right.memoryBytes }
                } else if left.cpuPercent != right.cpuPercent {
                    return (left.cpuPercent ?? -1) > (right.cpuPercent ?? -1)
                }
                return left.pid < right.pid
            }.prefix(20))
    }

    public func sample(_ report: ServerReport) async {
        generations[report, default: 0] += 1
        let current = generations[report]
        switch report {
        case .monitor:
            do {
                let sample = try await source.serverMetrics()
                guard generations[report] == current, !Task.isCancelled else { return }
                host = sample
                hostFailure = nil
            } catch {
                if generations[report] == current && !Task.isCancelled { hostFailure = String(describing: error) }
            }
        case .diagnostics:
            async let echo = source.diagnosticsRoundTrip()
            let start = ContinuousClock.now
            do {
                let sample = try await source.diagnostics()
                guard generations[report] == current, !Task.isCancelled else { return }
                diagnostics = sample
                httpTime = start.duration(to: .now)
                httpFailure = nil
            } catch {
                guard generations[report] == current, !Task.isCancelled else { return }
                httpFailure = String(describing: error)
                httpTime = nil
            }
            do {
                let latency = try await echo
                guard generations[report] == current, !Task.isCancelled else { return }
                echoTime = latency
                echoFailure = nil
            } catch {
                guard generations[report] == current, !Task.isCancelled else { return }
                echoFailure = String(describing: error)
                echoTime = nil
            }
        }
    }
}
