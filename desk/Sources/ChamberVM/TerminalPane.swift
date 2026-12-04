import Foundation

public enum TerminalPaneEvent {
    case reset(cols: UInt16?, rows: UInt16?)
    case bytes(Data)
    case ready(owner: Bool)
    case reconnecting(String)
    /// A passing note: something was not done, nothing else changed.
    case problem(String)
    /// What was typed may not have arrived: only taking control settles it.
    case uncertain(String)
    /// The shell was closed on the server.
    case closed
    case exited(Int)
}

@MainActor public protocol TerminalPane: AnyObject {
    func run(_ render: @escaping @MainActor (TerminalPaneEvent) -> Void) async
    func write(_ bytes: Data)
    func resize(cols: UInt16, rows: UInt16)
    func takeControl()
    func stop()
}
