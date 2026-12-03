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
    private static let notifier = SystemNotifier()
    @State private var connect = ConnectModel(keeper: store, probe: HealthProbe())

    var body: some Scene {
        Window("go-chamber", id: "main") {
            RootView(connect: connect) { address in
                let client = APIClient(address: address)
                let server = address.baseURL
                let model = WorkspaceModel(
                    sidebar: SidebarModel(sessions: client, events: EventSocket(address: address), search: client),
                    history: client,
                    actions: client, answers: client, starter: client, settings: client,
                    quotas: client, accounts: client,
                    completions: client, files: client, pictures: client,
                    shrink: { Thumbnail.shrink($0) }, keeper: client, seen: client, notifier: Self.notifier,
                    startKeeper: StartStore(server: server),
                    drafts: DraftStore(server: server),
                    lastOpen: Self.store.lastSession(on: server),
                    remember: { Self.store.saveLastSession($0, on: server) })
                // A notice the owner chose leads to its session.
                Self.notifier.opened = { [weak model] in model?.open($0) }
                return model
            }
        }
        .defaultSize(width: 1100, height: 720)
        .commands {
            StartCommands()
            FindCommands()
            GoCommands()
            CommandGroup(after: .appSettings) {
                Button("Change Server…") { connect.disconnect() }
                    .keyboardShortcut(",", modifiers: [.command, .shift])
            }
        }
    }
}
