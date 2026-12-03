import Foundation

public enum TerminalPaneEvent {
    case reset(cols: UInt16?, rows: UInt16?)
    case bytes(Data)
    case ready(owner: Bool)
    case reconnecting(String)
    case problem(String)
    case exited(Int)
}

@MainActor public protocol TerminalPane: AnyObject {
    func run(_ render: @escaping @MainActor (TerminalPaneEvent) -> Void) async
    func write(_ bytes: Data)
    func resize(cols: UInt16, rows: UInt16)
    func takeControl()
    func stop()
}
