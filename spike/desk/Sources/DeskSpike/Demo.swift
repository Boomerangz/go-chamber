import AppKit
import Carbon.HIToolbox
import Observation
import SpikeMarkdown
import SpikeNet
import SpikeTranscript
import SwiftTerm
import SwiftUI

/// The demo window for the owner's review: a SwiftUI shell around the
/// TextKit 2 transcript (variant B), a composer and one SwiftTerm view.
/// No @State anywhere: on the macOS 27 SDK it is a macro whose plugin only
/// ships with Xcode, so view state lives in @Observable models.
@Observable @MainActor final class DemoModel {
    var draft = ""
    var paletteShown = false
    var paletteQuery = ""
    var status = "Ready"
    var keyLog: [String] = []
    var sessions = ["Рефакторинг транскрипта", "Fix WebSocket 4001", "Терминал: htop и vim", "Spike review — ревью"]
    var selected: String? = "Рефакторинг транскрипта"
    @ObservationIgnored let transcript = DocumentTranscript()
    @ObservationIgnored var streamTask: Task<Void, Never>?
    @ObservationIgnored let highlighter = CodeHighlighter()

    func loadSample() {
        let sample = """
            ## Демо транскрипта: TextKit 2

            Это **один документ** TextKit 2: выделение мышью идёт через абзацы, списки, код и таблицы, а Cmd+C копирует таблицу как TSV. Mixed scripts: Привет, мир — hello, world.

            - Системный шрифт для текста, SF Mono для `кода`
            - Кириллица в моноширинном: `let привет = "мир"`
              - вложенный пункт со ссылкой на [документацию](https://example.com)
            - Cmd+F ищет по всему транскрипту

            ```swift
            /// Подсветка HighlightSwift — только на завершённых блоках.
            struct Session: Codable, Sendable {
                let id: String          // идентификатор
                var title: String?
                func greet() -> String { "Привет, \\(title ?? "мир")!" }
            }
            ```

            \(Corpus.wideTable)

            ```go
            func (s *server) websocket(w http.ResponseWriter, r *http.Request) {
            \tc, err := acceptSameOrigin(w, r) // Origin проверяется здесь
            \tif err != nil {
            \t\treturn
            \t}
            }
            ```

            > Цитата: широкая таблица выше прокручивается по горизонтали, не ломая строку.
            """
        let blocks = MarkdownRenderer.document(Corpus.markdown(blocks: 200)) + MarkdownRenderer.document(sample)
        transcript.load(blocks)
        transcript.highlightCode(using: highlighter)
        transcript.scrollToBottom()
    }

    func send() {
        let text = draft.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return }
        draft = ""
        status = "Sent: \(text.prefix(40))"
        transcript.beginLive()
        transcript.appendLive("**Вы:** \(text)\n\n")
        transcript.endLive()
        streamTask?.cancel()
        streamTask = Task { [weak self] in
            guard let self else { return }
            self.transcript.beginLive()
            for i in 0..<150 {
                if Task.isCancelled { break }
                self.transcript.appendLive(Corpus.delta(i))
                try? await Task.sleep(for: .milliseconds(20))
            }
            self.transcript.endLive()
        }
    }

    func logKey(_ e: NSEvent) {
        let source = TISCopyCurrentKeyboardInputSource()?.takeRetainedValue()
        var layout = "?"
        if let source, let name = TISGetInputSourceProperty(source, kTISPropertyLocalizedName) {
            layout = Unmanaged<CFString>.fromOpaque(name).takeUnretainedValue() as String
        }
        let mods = e.modifierFlags.intersection(.deviceIndependentFlagsMask)
        let line =
            "[\(layout)] keyCode=\(e.keyCode) chars=\(String(reflecting: e.characters ?? "")) ignoring=\(String(reflecting: e.charactersIgnoringModifiers ?? ""))\(mods.contains(.command) ? " ⌘" : "")"
        keyLog = Array((keyLog + [line]).suffix(4))
    }
}

struct TranscriptHost: NSViewRepresentable {
    let transcript: DocumentTranscript
    func makeNSView(context: Context) -> NSScrollView { transcript.scrollView }
    func updateNSView(_ nsView: NSScrollView, context: Context) {}
}

struct TerminalHost: NSViewRepresentable {
    let view: NSView
    func makeNSView(context: Context) -> NSView { view }
    func updateNSView(_ nsView: NSView, context: Context) {}
}

struct Shell: View {
    @Bindable var model: DemoModel
    let terminal: NSView

    var body: some View {
        NavigationSplitView {
            List(model.sessions, id: \.self, selection: $model.selected) { name in
                Label(name, systemImage: "bubble.left.and.text.bubble.right")
            }
            .navigationSplitViewColumnWidth(min: 180, ideal: 230)
        } detail: {
            VStack(spacing: 0) {
                VSplitView {
                    TranscriptHost(transcript: model.transcript).frame(minHeight: 250)
                    TerminalHost(view: terminal).frame(minHeight: 140, idealHeight: 220)
                }
                Divider()
                HStack(alignment: .bottom, spacing: 8) {
                    TextField("Сообщение агенту… (⌘↩ отправить, ⌘K палитра)", text: $model.draft, axis: .vertical)
                        .lineLimit(1...6)
                        .textFieldStyle(.plain)
                        .font(.body)
                        .padding(8)
                        .background(RoundedRectangle(cornerRadius: 8).fill(Color(nsColor: .textBackgroundColor)))
                        .overlay(RoundedRectangle(cornerRadius: 8).stroke(Color(nsColor: .separatorColor)))
                    Button("Отправить") { model.send() }
                        .keyboardShortcut(.return, modifiers: .command)
                }
                .padding(10)
                HStack {
                    Text(model.status).lineLimit(1)
                    Spacer()
                    Text(model.keyLog.last ?? "").font(.system(.caption, design: .monospaced)).lineLimit(1)
                }
                .font(.caption)
                .foregroundStyle(.secondary)
                .padding(.horizontal, 10)
                .padding(.bottom, 6)
            }
            .overlay(alignment: .top) {
                if model.paletteShown {
                    VStack(alignment: .leading, spacing: 6) {
                        TextField("Команда или сессия…", text: $model.paletteQuery)
                            .textFieldStyle(.roundedBorder)
                        ForEach(model.sessions.filter { model.paletteQuery.isEmpty || $0.localizedCaseInsensitiveContains(model.paletteQuery) }, id: \.self) {
                            Text($0)
                        }
                    }
                    .padding(12)
                    .frame(width: 420)
                    .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 10))
                    .shadow(radius: 12)
                    .padding(.top, 40)
                }
            }
        }
        .navigationTitle(model.selected ?? "go-chamber")
    }
}

/// The standard menu: app, Edit (with Find), View, Window, and the
/// session commands with their shortcuts.
@MainActor func buildMenu(model: DemoModel, target: MenuTarget) -> NSMenu {
    let main = NSMenu()
    func submenu(_ title: String, _ items: [NSMenuItem]) {
        let item = NSMenuItem(title: title, action: nil, keyEquivalent: "")
        let menu = NSMenu(title: title)
        items.forEach(menu.addItem)
        item.submenu = menu
        main.addItem(item)
    }
    func item(_ title: String, _ action: Selector?, _ key: String, _ mods: NSEvent.ModifierFlags = .command, tag: Int = 0)
        -> NSMenuItem
    {
        let i = NSMenuItem(title: title, action: action, keyEquivalent: key)
        i.keyEquivalentModifierMask = mods
        i.tag = tag
        return i
    }
    submenu(
        "DeskSpike",
        [
            item("About DeskSpike", #selector(NSApplication.orderFrontStandardAboutPanel(_:)), ""),
            .separator(),
            item("Hide DeskSpike", #selector(NSApplication.hide(_:)), "h"),
            item("Quit DeskSpike", #selector(NSApplication.terminate(_:)), "q"),
        ])
    let find = NSMenuItem(title: "Find", action: nil, keyEquivalent: "")
    let findMenu = NSMenu(title: "Find")
    findMenu.addItem(item("Find…", #selector(NSTextView.performFindPanelAction(_:)), "f", tag: 1))
    findMenu.addItem(item("Find Next", #selector(NSTextView.performFindPanelAction(_:)), "g", tag: 2))
    findMenu.addItem(item("Find Previous", #selector(NSTextView.performFindPanelAction(_:)), "g", [.command, .shift], tag: 3))
    find.submenu = findMenu
    submenu(
        "Edit",
        [
            item("Undo", Selector(("undo:")), "z"), item("Redo", Selector(("redo:")), "z", [.command, .shift]), .separator(),
            item("Cut", #selector(NSText.cut(_:)), "x"), item("Copy", #selector(NSText.copy(_:)), "c"),
            item("Paste", #selector(NSText.paste(_:)), "v"), item("Select All", #selector(NSText.selectAll(_:)), "a"),
            .separator(), find,
        ])
    let palette = item("Command Palette", #selector(MenuTarget.togglePalette), "k")
    palette.target = target
    let send = item("Send Message", #selector(MenuTarget.send), "\r")
    send.target = target
    submenu("Session", [palette, send])
    submenu("View", [item("Enter Full Screen", #selector(NSWindow.toggleFullScreen(_:)), "f", [.command, .control])])
    let window = NSMenuItem(title: "Window", action: nil, keyEquivalent: "")
    let windowMenu = NSMenu(title: "Window")
    windowMenu.addItem(item("Minimize", #selector(NSWindow.performMiniaturize(_:)), "m"))
    windowMenu.addItem(item("Zoom", #selector(NSWindow.performZoom(_:)), ""))
    window.submenu = windowMenu
    main.addItem(window)
    NSApp.windowsMenu = windowMenu
    return main
}

@MainActor final class MenuTarget: NSObject {
    let model: DemoModel
    init(model: DemoModel) { self.model = model }
    @objc func togglePalette() {
        model.paletteShown.toggle()
        model.status = "⌘K → palette \(model.paletteShown ? "shown" : "hidden")"
    }
    @objc func send() { model.send() }
}

/// Builds the demo window; connects the terminal to `server` (or starts one).
@MainActor final class Demo {
    let model = DemoModel()
    var window: NSWindow!
    var bridge: PTYBridge?
    var target: MenuTarget!
    var server: ChamberServer?
    var monitor: Any?

    func start(termCommand: String?, snapshot: String?) async {
        target = MenuTarget(model: model)
        NSApp.mainMenu = buildMenu(model: model, target: target)
        var terminalView: NSView = NSView()
        do {
            let server = try await ChamberServer.start()
            self.server = server
            let url = try await openTerminal(base: server.base, token: server.token, cols: 100, rows: 14)
            let mono = NSFont.monospacedSystemFont(ofSize: 12, weight: .regular)
            let bridge = PTYBridge(url: url, token: server.token, font: mono)
            bridge.log = { [weak self] in self?.model.status = $0 }
            bridge.onReady = { [weak bridge] in
                bridge?.type("export LANG=ru_RU.UTF-8 PS1='spike$ '; clear; echo 'Привет из PTY — 世界 👋 é 👩‍💻 🫠'\r")
                if let cmd = termCommand { bridge?.type(cmd + "\r") }
            }
            self.bridge = bridge
            bridge.start()
            terminalView = bridge.view
        } catch {
            model.status = "No server: \(error)"
        }
        model.loadSample()
        let host = NSHostingView(rootView: Shell(model: model, terminal: terminalView))
        window = NSWindow(
            contentRect: NSRect(x: 100, y: 100, width: 1280, height: 860),
            styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView], backing: .buffered, defer: false)
        window.contentView = host
        window.title = "go-chamber — spike"
        window.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)
        print("window number \(window.windowNumber)")
        monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { [model] e in
            MainActor.assumeIsolated { model.logKey(e) }
            return e
        }
        if let snapshot {
            try? await Task.sleep(for: .seconds(4))
            saveSnapshot(to: snapshot)
        }
    }

    /// Renders the window's content to PNG without screen-capture rights.
    func saveSnapshot(to path: String) {
        guard let view = window.contentView,
            let rep = view.bitmapImageRepForCachingDisplay(in: view.bounds)
        else { return }
        view.cacheDisplay(in: view.bounds, to: rep)
        try? rep.representation(using: .png, properties: [:])?.write(to: URL(fileURLWithPath: path))
        print("snapshot \(path)")
    }

    func stop() { server?.stop() }
}
