import ChamberClient
import ChamberPlatform
import ChamberUI
import ChamberVM
import SwiftUI

/// The composition root: the only place where the network, this Mac and the
/// views meet.
@main
struct ChamberDeskApp: App {
    @State private var connect = ConnectModel(keeper: ConnectionStore(), probe: HealthProbe())

    var body: some Scene {
        Window("go-chamber", id: "main") {
            RootView(connect: connect) { address in
                let client = APIClient(address: address)
                return WorkspaceModel(
                    sidebar: SidebarModel(sessions: client, events: EventSocket(address: address)), history: client)
            }
        }
        .defaultSize(width: 1100, height: 720)
        .commands {
            CommandGroup(after: .appSettings) {
                Button("Change Server…") { connect.disconnect() }
                    .keyboardShortcut(",", modifiers: [.command, .shift])
            }
        }
    }
}
