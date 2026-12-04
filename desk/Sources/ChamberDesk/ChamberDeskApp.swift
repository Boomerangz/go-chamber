import AppKit
import ChamberClient
import ChamberPlatform
import ChamberUI
import ChamberVM
import SwiftUI

/// The composition root: the only place where the network, this Mac and the
/// views meet.
@main
struct ChamberDeskApp: App {
    private static let badge = DockBadge()
    private static let store = ConnectionStore()
    private static let chimes = SessionChimes(
        enabled: UserDefaults.standard.bool(forKey: "sessionChimes"),
        save: { UserDefaults.standard.set($0, forKey: "sessionChimes") },
        play: { chime in NSSound(named: chime == .request ? "Glass" : "Pop")?.play() })
    private static let notifier = SystemNotifier()
    /// The reading setup, one for every window.
    private static let look = AppearanceModel(keeper: AppearanceStore())
    @State private var activeWorkspace: WorkspaceModel?
    @State private var connect = ConnectModel(keeper: store, probe: HealthProbe())

    init() {
        // The colours are chosen before the first view reads one.
        Dress.wear(Self.look.appearance)
        Self.look.changed = { Dress.wear($0) }
    }

    var body: some Scene {
        Window("go-chamber", id: "main") {
            Dressed(by: Self.look, minimum: CGSize(width: 640, height: 400)) {
                rootView
            }
            .onChange(of: activeWorkspace?.sidebar.waitingCount, initial: true) { _, waiting in
                Self.badge.show(waiting: waiting ?? 0)
            }
            .onChange(of: connect.state) { _, state in
                if case .connected = state {} else { activeWorkspace = nil }
            }
            .onDisappear { activeWorkspace = nil }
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
        Window("Session Overview", id: "overview") {
            Dressed(by: Self.look, minimum: CGSize(width: 330, height: 240)) {
                if case .connected = connect.state {
                    OverviewWindow(workspace: activeWorkspace)
                } else {
                    OverviewWindow(workspace: nil)
                }
            }
        }.defaultSize(width: 460, height: 560)
        Settings {
            Dressed(by: Self.look, titleBar: false) {
                SettingsView(model: Self.look)
            }
        }
    }

    private var rootView: some View {
        RootView(connect: connect) { address in
            let client = APIClient(address: address)
            let server = address.baseURL
            let model = WorkspaceModel(
                sidebar: SidebarModel(sessions: client, events: EventSocket(address: address), search: client),
                history: client,
                actions: client, answers: client, starter: client, settings: client,
                terminals: TerminalWorkspaceModel(server: client) { id, version in
                    TerminalPaneConnection(address: address, terminal: id, version: version)
                },
                changesSource: client, externalHistory: client, reportsSource: client, quotas: client, accounts: client,
                completions: client, files: client, pictures: client,
                shrink: { Thumbnail.shrink($0) }, keeper: client, seen: client, notifier: Self.notifier,
                chimes: Self.chimes,
                startKeeper: StartStore(server: server),
                drafts: DraftStore(server: server),
                lastOpen: Self.store.lastSession(on: server),
                remember: { Self.store.saveLastSession($0, on: server) })
            // A notice the owner chose leads to its session.
            Self.notifier.opened = { [weak model] in model?.open($0) }
            activeWorkspace = model
            return model
        }
    }
}
