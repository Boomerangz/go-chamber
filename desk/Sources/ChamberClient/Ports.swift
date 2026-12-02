import ChamberCore
import ChamberVM
import Foundation

// The view models read the server through their own protocols; these are
// the real server behind them.

extension APIClient: SessionsSource {}

extension EventSocket: EventsSource {
    public func open() -> AsyncThrowingStream<SocketFrame, any Error> {
        connect().frames
    }
}
