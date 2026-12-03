import ChamberClient
import ChamberPlatform
import ChamberUI
import ChamberVM
import SwiftUI

/// The composition root: the only place where the network, this Mac and the
/// views meet.
@main
struct ChamberDeskApp: App {
    private static let store = ConnectionStore()
    @State private var connect = ConnectModel(keeper: store, probe: HealthProbe())

    var body: some Scene {
        Window("go-chamber", id: "main") {
            RootView(connect: connect) { address in
                let client = APIClient(address: address)
                let server = address.baseURL
                return WorkspaceModel(
                    sidebar: SidebarModel(sessions: client, events: EventSocket(address: address)), history: client,
                    actions: client, answers: client, starter: client, settings: client,
                    startKeeper: StartStore(server: server),
                    drafts: DraftStore(server: server),
                    lastOpen: Self.store.lastSession(on: server),
                    remember: { Self.store.saveLastSession($0, on: server) })
            }
        }
        .defaultSize(width: 1100, height: 720)
        .commands {
            StartCommands()
            CommandGroup(after: .appSettings) {
                Button("Change Server…") { connect.disconnect() }
                    .keyboardShortcut(",", modifiers: [.command, .shift])
            }
        }
    }
}
