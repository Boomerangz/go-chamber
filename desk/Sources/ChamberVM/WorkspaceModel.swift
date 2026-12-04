import ChamberCore
import ChamberWire
import Foundation
import Observation

/// Where the window's words for the owner outside it go.
public protocol OwnerNotifier: Sendable {
    /// Shows a notice in place of an older one of its tag. aloud is false
    /// when the owner is at another device, which makes the sound.
    @MainActor func show(_ notice: Notice, aloud: Bool)
    /// Takes back what is shown under a tag.
    @MainActor func withdraw(tag: String)
}

/// A window that tells nothing outside itself.
public struct NoNotices: OwnerNotifier {
    public init() {}
    public func show(_ notice: Notice, aloud: Bool) {}
    public func withdraw(tag: String) {}
}

/// One server's window: the sidebar and the session open beside it. The
/// sidebar holds the connection; what it hears goes on to the open
/// transcript and to the composers of the sessions visited.
@MainActor @Observable
public final class WorkspaceModel {
    /// How many transcripts left behind are kept for a revisit.
    public static let keptTranscripts = 5

    @ObservationIgnored private let changesSource: (any ChangesSource)?
    public private(set) var changes: ChangesModel?
    public var showsChanges = false
    public private(set) var overviewFailure: String?
    @ObservationIgnored private let seenReporter: any SeenReporter
    @ObservationIgnored private var overviewFeeds: [SessionID: TranscriptModel] = [:]
    public let chimes: SessionChimes?
    public let reports: ServerReportsModel?
    public let imports: ImportHistoryModel?
    public var showsImports = false
    public let terminals: TerminalWorkspaceModel?
    public let sidebar: SidebarModel
    /// The form a new session starts from.
    public let start: StartModel
    /// The open session's transcript.
    public private(set) var transcript: TranscriptModel?
    /// The open session's composer.
    public private(set) var composer: ComposerModel?
    /// The open session's model, effort and mode.
    public private(set) var settings: SettingsModel?
    /// What waits for the owner in the open session, oldest first.
    public private(set) var requests: [RequestModel] = []
    /// The file the owner looks at, of the open session's folder.
    public private(set) var viewer: FileViewerModel?
    /// The pictures of the owner's messages, small, for every session seen.
    public let pictures: PictureShelf
    /// The housekeeping of the list.
    public let keeping: KeepingModel
    /// The quick switcher over the list.
    public let switcher: SwitcherModel
    /// The agents' subscription limits.
    public let quotas: QuotasModel
    /// The agents' accounts.
    public let accounts: AccountsModel
    /// The list of sessions stands beside the open one.
    public private(set) var showsSidebar = true

    @ObservationIgnored private let history: any HistorySource
    @ObservationIgnored private let actions: any SessionActions
    @ObservationIgnored private let answers: any RequestAnswers
    @ObservationIgnored private let settingsServer: any SessionSettings
    @ObservationIgnored private let catalog: ModelCatalog
    @ObservationIgnored private let notifier: any OwnerNotifier
    @ObservationIgnored private let completions: any CompletionSource
    @ObservationIgnored private let files: any FileSource
    @ObservationIgnored private let pictureSource: any PictureSource
    /// Tells the server where the owner looks.
    @ObservationIgnored private var visits: Visits
    /// The end of the open transcript is on screen: the view says.
    @ObservationIgnored private var endInView = false
    @ObservationIgnored private var notices = Notices()
    /// The cards of the requests still open, the half-made answers in
    /// them included.
    @ObservationIgnored private var cards: [RequestID: RequestModel] = [:]
    @ObservationIgnored private let drafts: any DraftKeeper
    /// The composers of the sessions visited: a queue keeps going after
    /// the owner looks elsewhere.
    @ObservationIgnored private var composers: [SessionID: ComposerModel] = [:]
    @ObservationIgnored private let sleep: @MainActor (Duration) async -> Void
    @ObservationIgnored private let remember: @MainActor (SessionID?) -> Void
    /// The session to come back to, until the list has been asked about it.
    @ObservationIgnored private var lastOpen: SessionID?
    @ObservationIgnored private var kept = Recent<SessionID, TranscriptModel.Kept>(limit: keptTranscripts)
    @ObservationIgnored private var catchingUp: Task<Void, Never>?

    /// lastOpen is the session this server's window showed last time: it
    /// opens again once the list has it. remember is told what to come
    /// back to next time.
    public init(
        sidebar: SidebarModel, history: any HistorySource, actions: any SessionActions,
        answers: any RequestAnswers, starter: any SessionStarter, settings: any SessionSettings,
        terminals: TerminalWorkspaceModel? = nil, changesSource: (any ChangesSource)? = nil,
        externalHistory: (any ExternalHistorySource)? = nil, reportsSource: (any ServerReportsSource)? = nil,
        quotas: any QuotaSource = NoQuotas(), accounts: any AccountSource = NoAccounts(),
        completions: any CompletionSource = NoCompletions(), files: any FileSource = NoFiles(),
        pictures: any PictureSource = NoPictures(),
        shrink: @escaping @Sendable (Data) -> Data? = { $0 },
        keeper: any SessionKeeper = NoKeeper(), seen: any SeenReporter = NoSeen(),
        notifier: any OwnerNotifier = NoNotices(), chimes: SessionChimes? = nil,
        startKeeper: any StartKeeper = MemoryStart(),
        drafts: any DraftKeeper = MemoryDrafts(), lastOpen: SessionID? = nil,
        remember: @escaping @MainActor (SessionID?) -> Void = { _ in },
        sleep: @escaping @MainActor (Duration) async -> Void = { try? await Task.sleep(for: $0) }
    ) {
        reports = reportsSource.map { ServerReportsModel(source: $0) }
        imports = externalHistory.map { ImportHistoryModel(source: $0) }
        self.changesSource = changesSource
        self.terminals = terminals
        self.sidebar = sidebar
        self.history = history
        self.actions = actions
        self.answers = answers
        settingsServer = settings
        catalog = ModelCatalog(settings: settings)
        self.notifier = notifier
        self.chimes = chimes
        seenReporter = seen
        self.completions = completions
        self.files = files
        pictureSource = pictures
        self.pictures = PictureShelf(source: pictures, shrink: shrink)
        visits = Visits(reporter: seen, sleep: sleep) { [sidebar] in sidebar.learn($0) }
        self.drafts = drafts
        self.lastOpen = lastOpen
        self.remember = remember
        self.sleep = sleep
        start = StartModel(starter: starter, keeper: startKeeper, sidebar: sidebar)
        keeping = KeepingModel(keeper: keeper, sidebar: sidebar, sleep: sleep)
        switcher = SwitcherModel(sidebar: sidebar)
        let limits = QuotasModel(source: quotas)
        self.quotas = limits
        self.accounts = AccountsModel(source: accounts, quotas: limits, sleep: sleep)
        switcher.agents = { [weak self] in self?.start.form.agents ?? [] }
        switcher.go = { [weak self] in self?.open($0) }
        switcher.start = { [weak self] agent, folder in self?.start.start(agent, in: folder) }
        keeping.gone = { [weak self] _ in self?.leaveIfGone() }
        keeping.agents = { [weak self] in self?.start.form.agents ?? [] }
        // A fork is made to go on in.
        keeping.forked = { [weak self] in self?.open($0.id) }
        // A session says nothing until its first turn: the list is asked,
        // and the new one is opened.
        start.started = { [weak self] session in
            await self?.sidebar.reload()
            self?.open(session.id)
        }
        sidebar.listener = { [weak self] in self?.take($0) }
        sidebar.loaded = { [weak self] in
            self?.followSessions()
            self?.followRequests()
            self?.comeBack()
            self?.read()
        }
        sidebar.connectionChanged = { [weak self] in self?.followConnection() }
    }

    /// Keeps the window connected until cancelled or refused.
    public func run() async {
        Task { await start.load() }
        await sidebar.run()
    }

    public var overviewSessions: [SessionSnapshot] {
        let listed = sidebar.listed.filter { session in
            guard session.archivedAt == nil else { return false }
            if sidebar.waiting(in: session.id) > 0 { return true }
            return session.parentId == nil && (session.status == .running || SessionList.isUnseen(session))
        }
        func priority(_ session: SessionSnapshot) -> Int {
            if sidebar.waiting(in: session.id) > 0 { return 0 }
            return session.status == .running ? 1 : 2
        }
        return listed.sorted { lhs, rhs in
            if priority(lhs) != priority(rhs) { return priority(lhs) < priority(rhs) }
            return (lhs.activeAt ?? .distantPast) > (rhs.activeAt ?? .distantPast)
        }
    }

    public func overviewFeed(for id: SessionID) -> TranscriptModel {
        if let existing = overviewFeeds[id] { return existing }
        let feed = TranscriptModel(session: id, history: history, sleep: sleep)
        overviewFeeds[id] = feed
        return feed
    }

    public func closeOverviewFeed(_ id: SessionID) {
        overviewFeeds.removeValue(forKey: id)?.close()
    }

    public func dismissResult(_ id: SessionID) async {
        do {
            sidebar.learn(try await seenReporter.markSeen(id, upTo: nil))
            overviewFailure = nil
        } catch { overviewFailure = String(describing: error) }
    }

    public func overviewRequests(for id: SessionID) -> [RequestModel] {
        sidebar.requests(of: id).map { card(for: $0) }
    }

    private func card(for request: Request) -> RequestModel {
        if let stored = cards[request.id] { return stored }
        let card = RequestModel(
            RequestCard(request, agent: sidebar.session(request.sessionId)?.agent), answers: answers, sleep: sleep)
        cards[request.id] = card
        return card
    }

    /// Goes a session down (1) or up (-1) the list as it stands: what a
    /// fold hides is stepped over.
    public func step(_ step: Int) {
        let shown = SidebarRows.sessions(in: sidebar.rows(now: Date()))
        guard let next = SessionList.step(from: sidebar.activeID, in: shown, by: step) else { return }
        open(next)
    }

    /// Goes to the next session that waits for the owner.
    public func goToNextWaiting() {
        guard let next = SessionList.nextWaiting(after: sidebar.activeID, among: sidebar.waitingSessions) else {
            return
        }
        open(next)
    }

    /// Puts the list of sessions away, or brings it back.
    public func toggleSidebar() {
        showsSidebar.toggle()
    }

    /// Calls the list's search field to the keyboard, with the list.
    public func searchSessions() {
        showsSidebar = true
        sidebar.callSearch()
    }

    /// Shows a session. The one already open stays as it is, unless its
    /// transcript failed to load: then opening it tries anew.
    public func open(_ id: SessionID) {
        reports?.presented = nil
        if terminals?.place == .workspace { terminals?.place = nil }
        if let transcript, transcript.sessionID == id, !transcript.phase.isFailed { return }
        // What the owner picks is where they are, whatever was open before.
        lastOpen = nil
        if sidebar.activeID != id { remember(id) }
        leave()
        let opened = TranscriptModel(
            session: id, history: history, kept: kept[id], pictures: pictures,
            seen: sidebar.session(id)?.seen?.item, sleep: sleep)
        opened.changed = { [weak self] in self?.read() }
        endInView = false
        changes = changesSource.map { ChangesModel(session: id, source: $0) }
        transcript = opened
        composer = composer(of: id)
        sidebar.activeID = id
        let settings = SettingsModel(session: id, settings: settingsServer, catalog: catalog, sidebar: sidebar)
        self.settings = settings
        // The model goes by its name once the agent's list is here.
        Task { await settings.loadModels() }
        followRequests()
        catchUp(opened)
        look()
    }

    /// The window says whether the owner sees it and is at it.
    public func attend(_ attention: Attention) {
        sidebar.attention = attention
        look()
        read()
    }

    /// The view says whether the end of the open transcript is on screen:
    /// only then has the owner read up to it.
    public func reachedEnd(_ inView: Bool) {
        guard endInView != inView else { return }
        endInView = inView
        read()
    }

    /// The messages of the open session that are on their way: sent, and
    /// not in its transcript yet.
    public var pending: [Outgoing] {
        guard let transcript, let composer else { return [] }
        return composer.outbox.unrecorded(in: transcript.chat, historical: transcript.historical)
    }

    /// Sends what is typed in the open session.
    public func submit() {
        guard let transcript, let composer else { return }
        composer.submit(after: Outbox.lastOwnMessage(in: transcript.chat))
    }

    /// Follows a link in what an agent said. A file of the open session
    /// is shown here; a web address is handed back for the system to open,
    /// and anything else an agent wrote is followed nowhere.
    public func follow(_ link: String) -> URL? {
        if FileLink.path(of: link) != nil {
            guard let session = sidebar.activeID,
                let shown = FileViewerModel(link: link, session: session, folder: sidebar.open?.cwd, files: files)
            else { return nil }
            viewer = shown
            Task { await shown.load() }
            return nil
        }
        guard let address = URL(string: link), let scheme = address.scheme?.lowercased(),
            ["http", "https", "mailto"].contains(scheme)
        else { return nil }
        return address
    }

    /// Shows a picture of the open session's messages whole.
    public func openPicture(_ id: String) {
        guard let session = sidebar.activeID else { return }
        let shown = FileViewerModel(picture: id, session: session, pictures: pictureSource)
        viewer = shown
        Task { await shown.load() }
    }

    /// Puts the file away.
    public func closeViewer() {
        viewer = nil
    }

    /// Leaves nothing open.
    public func close() {
        leave()
        transcript = nil
        composer = nil
        settings = nil
        sidebar.activeID = nil
        followRequests()
        lastOpen = nil
        remember(nil)
    }

    // MARK: - Internals

    /// Opens what was open last time, if the server still has it.
    private func comeBack() {
        guard let id = lastOpen else { return }
        lastOpen = nil
        guard transcript == nil, sidebar.session(id) != nil else { return }
        open(id)
    }

    /// The open session was deleted, or the one it is a subagent of:
    /// there is nothing to show of it.
    private func leaveIfGone() {
        guard let id = sidebar.activeID, sidebar.session(id) == nil else { return }
        close()
        // Its transcript is of no use to anyone.
        kept.remove(id)
    }

    /// Ends the visit to the open session, keeping a whole transcript for
    /// the next one.
    private func leave() {
        showsChanges = false
        changes = nil
        catchingUp?.cancel()
        catchingUp = nil
        // A file belongs to the session it was mentioned in.
        viewer = nil
        guard let transcript else { return }
        // A look that waited to be told is told now.
        visits.flush(transcript.sessionID)
        if let whole = transcript.kept { kept.put(whole, for: transcript.sessionID) }
        transcript.close()
    }

    private func take(_ frame: SocketFrame) {
        switch frame {
        case .serverVersion:
            // A socket hears only what happens from now on: what was said
            // before it connected is in history.
            for feed in overviewFeeds.values { Task { await feed.resync() } }
            pictures.tryAgain()
            if let transcript { catchUp(transcript) }
            Task { await greet() }
        case .event(let event):
            if showsChanges, event.sessionId == sidebar.activeID, event.type == .turnEnded, let changes {
                Task { await changes.refresh() }
            }
            quotas.hear(event)
            overviewFeeds[event.sessionId]?.receive(event)
            transcript?.receive(event)
            // Where the owner stopped may have moved on another device.
            if event.session != nil, event.sessionId == sidebar.activeID { read() }
            follow(event)
            tell(event)
            if event.type == .sessionRemoved {
                keeping.forget(event.sessionId)
                leaveIfGone()
            }
            if event.request != nil || event.type == .sessionRemoved { followRequests() }
        case .presence:
            break
        }
    }

    /// A connection is made: what the foot of the list tells is read anew.
    /// The quotas may have changed unheard; an account is asked about when
    /// it is first shown, and again when its check failed.
    private func greet() async {
        async let limits: Void = quotas.load()
        if start.form.agents.isEmpty { await start.load() }
        await accounts.show(start.form.agents)
        await accounts.connected()
        await limits
    }

    /// Says outside the window what the owner is not looking at.
    private func tell(_ event: Event) {
        let id = event.sessionId
        let watching = sidebar.presence.isWatching(id)
        chimes?.hear(event.type, audibleHere: watching || sidebar.presence.isOwnersLast)
        switch notices.move(for: event, in: sidebar.session(id), watching: watching) {
        case .show(let notice): notifier.show(notice, aloud: chimes == nil && sidebar.presence.isOwnersLast)
        case .withdraw(let tag): notifier.withdraw(tag: tag)
        case nil: break
        }
    }

    /// The owner looks at the open session: that its turn ended is no
    /// news to them any more.
    private func look() {
        guard let id = sidebar.activeID, sidebar.presence.isWatching(id) else { return }
        notifier.withdraw(tag: Notices.turnTag(of: id))
    }

    /// Finds what is new in the open transcript, and tells the server
    /// where the owner looks: at the session, and, with its end on screen,
    /// at the last thing said.
    private func read() {
        guard let transcript else { return }
        let id = transcript.sessionID
        let session = sidebar.session(id)
        let visible = sidebar.attention.visible
        transcript.look(seen: session?.seen?.item, visible: visible)
        guard let session else { return }
        guard visible else {
            visits.flush(id)
            return
        }
        guard transcript.phase == .ready else { return }
        let read = endInView ? transcript.chat.order.last : nil
        if SessionList.needsReport(session, item: read) {
            visits.report(id, item: read, endedAt: session.endedAt)
        }
    }

    private func catchUp(_ transcript: TranscriptModel) {
        catchingUp = Task { await transcript.resync() }
    }

    /// The composer of a session: the one from an earlier visit, or a new
    /// one that knows what the session is doing.
    private func composer(of id: SessionID) -> ComposerModel {
        if let known = composers[id] {
            // The list may have learnt the session's agent since.
            if let agent = sidebar.session(id)?.agent { known.completion.agent = agent }
            return known
        }
        let made = ComposerModel(
            session: id, actions: actions, drafts: drafts, completions: completions, sleep: sleep)
        made.completion.agent = sidebar.session(id)?.agent
        made.status = sidebar.session(id)?.status ?? .detached
        made.online = sidebar.connection == .online
        composers[id] = made
        return made
    }

    /// Tells a session's composer what the event changed for it.
    private func follow(_ event: Event) {
        if event.type == .sessionRemoved {
            // Nobody will finish what was typed there.
            drafts.keep("", of: event.sessionId)
            if composer?.sessionID != event.sessionId { composers[event.sessionId] = nil }
            return
        }
        guard let composer = composers[event.sessionId] else { return }
        if let status = sidebar.session(event.sessionId)?.status { composer.status = status }
        if event.type == .turnStarted || event.type == .turnEnded { composer.turnMoved() }
    }

    /// The list came anew: it knows what the socket did not say.
    private func followSessions() {
        for (id, composer) in composers {
            if let status = sidebar.session(id)?.status { composer.status = status }
        }
    }

    /// Brings the open session's cards in line with what waits there.
    /// A card is made once per request and dropped when the request is.
    private func followRequests() {
        let waiting = sidebar.activeID.map(sidebar.requests(of:)) ?? []
        let shown = waiting.map { card(for: $0) }
        let open = sidebar.openRequests
        cards = cards.filter { open.contains($0.key) }
        if shown.map(\.id) != requests.map(\.id) || zip(shown, requests).contains(where: { $0 !== $1 }) {
            requests = shown
        }
    }

    private func followConnection() {
        let online = sidebar.connection == .online
        for composer in composers.values { composer.online = online }
    }
}

extension TranscriptFeed.Phase {
    public var isFailed: Bool {
        if case .failed = self { true } else { false }
    }
}
