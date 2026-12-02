import ChamberCore
import ChamberVM
import Foundation

/// Asks an address for its health with the token: one request tells a
/// go-chamber from a stranger and a good token from a bad one.
public struct HealthProbe: ServerProbe {
    private let transport: any HTTPTransport

    /// The default transport gives up after a few seconds: a wrong address
    /// should not hold the form for a minute.
    public init(transport: any HTTPTransport = HealthProbe.impatient) {
        self.transport = transport
    }

    public static var impatient: URLSession {
        let configuration = URLSessionConfiguration.ephemeral
        configuration.timeoutIntervalForRequest = 5
        return URLSession(configuration: configuration)
    }

    public func probe(_ address: ServerAddress) async -> ProbeResult {
        do {
            let health = try await APIClient(address: address, transport: transport).health()
            guard health.status == "ok" else { return .notChamber("its health is “\(health.status)”") }
            return .ok(protocolVersion: health.protocol)
        } catch APIError.unauthorized {
            return .unauthorized
        } catch APIError.unreachable(let why) {
            return .unreachable(why)
        } catch APIError.malformed {
            return .notChamber("it does not answer as the API does")
        } catch APIError.refused(let status, _, _) {
            return .notChamber("it answers HTTP \(status)")
        } catch {
            return .unreachable("cancelled")
        }
    }
}
