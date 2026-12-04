import ChamberWire
import Foundation

/// One frame of the events socket `/api/ws`, decoded with the generated
/// `ChamberWire` types: the hello, presence, or a domain event.
public enum Frame: Sendable, Equatable {
    case version(ServerVersionFrame)
    case presence(PresenceFrame)
    case event(Event)
    case undecodable(String)

    public static func decode(_ data: Data) -> Frame {
        struct Peek: Decodable { var type: String? }
        let decoder = WireCoding.decoder
        do {
            let peek = try decoder.decode(Peek.self, from: data)
            switch peek.type {
            case "server.version": return .version(try decoder.decode(ServerVersionFrame.self, from: data))
            case "presence": return .presence(try decoder.decode(PresenceFrame.self, from: data))
            default: return .event(try decoder.decode(Event.self, from: data))
            }
        } catch {
            return .undecodable("\(error) in \(String(decoding: data.prefix(300), as: UTF8.self))")
        }
    }
}

/// What a socket client reports, in order.
public enum SocketEvent: Sendable, Equatable {
    case open
    case frame(Frame)
    case binary(Data)
    case closed(code: Int, reason: String)
    case failed(String)
}
