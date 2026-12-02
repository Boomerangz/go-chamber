import ChamberWire
import Foundation

/// One message of the server's event stream.
public enum SocketFrame: Sendable, Equatable {
    /// The first frame: which server this is and the protocol it speaks.
    case serverVersion(ServerVersionFrame)
    /// Which client the owner was at last.
    case presence(PresenceFrame)
    case event(Event)

    public init(json: Data) throws {
        struct Kind: Decodable {
            var type: String
        }
        switch try WireCoding.decoder.decode(Kind.self, from: json).type {
        case Wire.frameServerVersion:
            self = .serverVersion(try WireCoding.decoder.decode(ServerVersionFrame.self, from: json))
        case Wire.framePresence:
            self = .presence(try WireCoding.decoder.decode(PresenceFrame.self, from: json))
        default:
            self = .event(try WireCoding.decoder.decode(Event.self, from: json))
        }
    }
}

/// Why a connection's stream of frames stopped.
public enum SocketEnd: Error, Equatable, Sendable {
    /// The token is wrong or missing.
    case unauthorized
    /// The client read too slowly and the server dropped events: reconnect
    /// and fetch what was missed over HTTP.
    case lagged
    case closed(code: Int, reason: String)
    /// The connection broke or never opened.
    case failed(String)

    public init(closeCode: Int, reason: String) {
        self = closeCode == Wire.statusLagged ? .lagged : .closed(code: closeCode, reason: reason)
    }
}
