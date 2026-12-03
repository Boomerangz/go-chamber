import ChamberCore
import ChamberWire
import Foundation
import Observation

/// Why a session did not start, as the form tells it apart.
public enum StartRefusal: Error, Equatable, Sendable {
    /// The folder is not there (or is not a folder): said at the field.
    case existingBranch(String)
    case folder(String)
    /// Anything else, in words.
    case other(String)
}

extension StartRefusal: CustomStringConvertible {
    public var description: String {
        switch self {
        case .folder(let why), .other(let why), .existingBranch(let why): why
        }
    }
}

/// The server as the start form asks it.
public protocol SessionStarter: Sendable {
    /// The agents the server has and whether their CLI is installed.
    func agents() async throws -> [CLIStatus]
    /// Starts a session; throws StartRefusal when the server will not.
    func start(_ agent: AgentKind, in folder: String) async throws -> SessionSnapshot
    func startWorktree(_ agent: AgentKind, in folder: String, branch: String, continuing: Bool) async throws
        -> SessionSnapshot
    /// The folders under path on the server; "" is its home.
    func folders(at path: String, hidden: Bool) async throws -> FolderListing
}

/// What the form remembers between runs.
@MainActor
public protocol StartKeeper: AnyObject {
    var lastAgent: AgentKind? { get set }
    var lastFolder: String { get set }
}

/// Remembers for as long as the window lives.
@MainActor
public final class MemoryStart: StartKeeper {
    public var lastAgent: AgentKind?
    public var lastFolder = ""

    public init() {}
}

/// The server's folders, one listing at a time: the owner walks them to
/// where a session should start.
@MainActor @Observable
public final class FolderBrowser {
    /// What was listed last; it stays while the next loads or fails.
    public private(set) var listing: FolderListing?
    public private(set) var isLoading = false
    public private(set) var failure: String?
    public var showsHidden = false {
        didSet { if showsHidden != oldValue, let listing { open(at: listing.path) } }
    }

    @ObservationIgnored private let starter: any SessionStarter
    /// Only the answer to the last question is taken.
    @ObservationIgnored private var asked = 0

    init(starter: any SessionStarter) {
        self.starter = starter
    }

    /// Lists a folder of the server; "" is its home.
    public func open(at path: String) {
        list(path, afterFailure: nil)
    }

    private func list(_ path: String, afterFailure said: String?) {
        asked += 1
        let mine = asked
        isLoading = true
        Task {
            do {
                let listed = try await starter.folders(at: path, hidden: showsHidden)
                guard mine == asked else { return }
                listing = listed
                failure = said
            } catch {
                guard mine == asked else { return }
                failure = said ?? "Couldn't list the folder: \(error)"
                // With nothing listed there is nowhere to walk on from:
                // home is, and the complaint stays over it.
                if listing == nil, !path.isEmpty {
                    list("", afterFailure: failure)
                    return
                }
            }
            isLoading = false
        }
    }

    public func enter(_ folder: Folder) {
        open(at: folder.path)
    }

    public func up() {
        guard let parent = listing?.parent, !parent.isEmpty else { return }
        open(at: parent)
    }

    public func home() {
        open(at: "")
    }
}

/// The start form: an agent, a folder, and a session out of them.
@MainActor @Observable
public final class StartModel {
    /// How many recent folders are offered as chips.
    static let chips = 5

    public private(set) var form: StartForm
    /// The form is unfolded; folded, it is one line over the sessions.
    public var isOpen = false
    public private(set) var isStarting = false
    /// The folder a project's own "+" is starting a session in.
    public private(set) var startingIn: String?
    /// What is wrong with the folder, said at its field until it is edited.
    public private(set) var folderProblem: String?
    /// Why a session did not start, when it was not the folder.
    public private(set) var failure: String?
    public var usesWorktree = false {
        didSet { if usesWorktree != oldValue { clearBranchOffer() } }
    }
    public var branch = "" {
        didSet { if branch != oldValue { clearBranchOffer() } }
    }
    private var offeredFolder: String?
    public var canContinueBranch: Bool { usesWorktree && offeredFolder == StartForm.cleaned(folder) }

    private func clearBranchOffer() {
        offeredFolder = nil
        failure = nil
    }

    public func continueBranch() {
        guard !isStarting, canContinueBranch else { return }
        begin(agent, in: StartForm.cleaned(folder), from: nil, continuing: true)
    }

    public let browser: FolderBrowser

    /// Called with a session once it started.
    @ObservationIgnored public var started: (@MainActor (SessionSnapshot) async -> Void)?

    @ObservationIgnored private let starter: any SessionStarter
    @ObservationIgnored private let keeper: any StartKeeper
    @ObservationIgnored private let sidebar: SidebarModel
    private var remembered: String

    public init(starter: any SessionStarter, keeper: any StartKeeper = MemoryStart(), sidebar: SidebarModel) {
        self.starter = starter
        self.keeper = keeper
        self.sidebar = sidebar
        form = StartForm(picked: keeper.lastAgent ?? .claude)
        remembered = keeper.lastFolder
        browser = FolderBrowser(starter: starter)
    }

    /// Asks which agents the server has. A failure leaves every known
    /// agent on offer: the server says why not when one is started.
    public func load() async {
        if let agents = try? await starter.agents() { form.agents = agents }
    }

    public var agent: AgentKind { form.agent }

    public func pick(_ agent: AgentKind) {
        form.picked = agent
        keeper.lastAgent = agent
        failure = nil
    }

    /// The folder in the field.
    public var folder: String {
        get { form.folder(open: sidebar.open, remembered: remembered, among: sidebar.listed) }
        set {
            clearBranchOffer()
            form.typed = newValue
            folderProblem = nil
            failure = nil
        }
    }

    /// The folders sessions were last started in, newest first.
    public var recent: [Project] {
        SessionList.recentProjects(sidebar.listed, limit: Self.chips)
    }

    /// Starts browsing from the folder in the field, or from home.
    public func browse() {
        let from = StartForm.cleaned(folder)
        browser.open(at: from)
    }

    /// Takes the folder the browser stands in.
    public func take(_ browser: FolderBrowser) {
        if let path = browser.listing?.path { folder = path }
    }

    /// Starts a session with what the form holds.
    public func submit() {
        guard !isStarting else { return }
        if let problem = StartForm.problem(with: folder) {
            folderProblem = problem
            return
        }
        begin(agent, in: StartForm.cleaned(folder), from: nil)
    }

    /// Starts a session in a project's folder with the agent chosen last:
    /// the "+" beside the project.
    public func start(in folder: String) {
        guard !isStarting else { return }
        begin(agent, in: folder, from: folder)
    }

    /// Starts a session with a given agent in a folder the list knows:
    /// the quick switcher's "New … session in …".
    public func start(_ agent: AgentKind, in folder: String) {
        guard !isStarting else { return }
        begin(agent, in: folder, from: folder)
    }

    private func begin(_ agent: AgentKind, in folder: String, from project: String?, continuing: Bool = false) {
        let requestedBranch =
            project == nil && usesWorktree ? branch.trimmingCharacters(in: .whitespacesAndNewlines) : nil
        offeredFolder = nil
        isStarting = true
        startingIn = project
        folderProblem = nil
        failure = nil
        Task {
            do {
                let session: SessionSnapshot
                if let requestedBranch {
                    session = try await starter.startWorktree(
                        agent, in: folder, branch: requestedBranch, continuing: continuing)
                } else {
                    session = try await starter.start(agent, in: folder)
                }
                usesWorktree = false
                branch = ""
                keeper.lastFolder = folder
                remembered = folder
                form.typed = nil
                isOpen = false
                await started?(session)
            } catch StartRefusal.existingBranch(let why) {
                if usesWorktree && branch.trimmingCharacters(in: .whitespacesAndNewlines) == requestedBranch
                    && StartForm.cleaned(self.folder) == folder
                {
                    offeredFolder = folder
                    failure = why
                }
            } catch StartRefusal.folder(let why) where project == nil {
                folderProblem = why
                isOpen = true
            } catch {
                failure = "Couldn't start the session: \(error)"
            }
            isStarting = false
            startingIn = nil
        }
    }
}
