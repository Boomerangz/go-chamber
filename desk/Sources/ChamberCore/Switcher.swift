import ChamberWire
import Foundation

/// A line of the quick switcher: a session to go to, or one to start.
public struct SwitcherEntry: Equatable, Sendable, Identifiable {
    public enum Kind: Equatable, Sendable {
        case session(SessionID)
        /// A session the switcher can start in a known folder.
        case new(agent: AgentKind, cwd: String)
    }

    public var kind: Kind
    public var title: String
    /// The places of the title's characters that matched.
    public var titleHits: [Int]
    /// The folder: by its short name for a session, whole for a new one.
    public var detail: String
    public var detailHits: [Int]
    public var waiting: Int
    /// What a session shows of itself; a new one has no state.
    public var status: ShownStatus?
    /// When a session was last active.
    public var at: Date?
    /// The window shows this session.
    public var current: Bool
    /// A session put away: found only by a query, and listed below
    /// everything else.
    public var archived: Bool

    public var id: String {
        switch kind {
        case .session(let id): "session:\(id)"
        case .new(let agent, let cwd): "new:\(agent.rawValue):\(cwd)"
        }
    }
}

/// The rules of the quick switcher's list.
public enum Switcher {
    /// The agents a new session is offered with while the server has not
    /// said which it has.
    public static let usualAgents: [AgentKind] = [.claude, .codex, .opencode]

    public struct Match: Equatable, Sendable {
        public var score: Int
        public var hits: [Int]
    }

    /// Finds the word's letters in order in the text, case aside. A run of
    /// letters beats scattered ones, and a start of a word beats a middle.
    public static func fuzzyMatch(_ text: String, _ word: String) -> Match? {
        let hay = text.map { $0.lowercased() }
        let needle = word.map { $0.lowercased() }
        if needle.isEmpty { return Match(score: 0, hits: []) }
        if let at = run(of: needle, in: hay) {
            let score = 100 + (boundary(text, at) ? 20 : 0) - min(at, 20)
            return Match(score: score, hits: Array(at..<at + needle.count))
        }
        var hits: [Int] = []
        var score = 0
        var from = 0
        for letter in needle {
            guard let at = hay[from...].firstIndex(of: letter) else { return nil }
            score += 1 + (hits.last == at - 1 ? 5 : 0) + (boundary(text, at) ? 3 : 0)
            hits.append(at)
            from = at + 1
        }
        return Match(score: score, hits: hits)
    }

    /// The switcher's list: what needs the owner first, then what runs,
    /// then the most recent; after the sessions, the new ones it can start.
    /// A query keeps the entries whose title or folder holds every word's
    /// letters in order, closest matches first, and finds archived sessions
    /// too, last of all; without one they stay out.
    public static func entries(
        sessions: [SessionSnapshot], query: String, activeID: SessionID? = nil, agents: [AgentKind] = usualAgents,
        waiting: (SessionSnapshot) -> Int = { _ in 0 }
    ) -> [SwitcherEntry] {
        let words = query.split(whereSeparator: \.isWhitespace).map(String.init)
        let names = SessionList.folderNames(sessions.map(\.cwd))
        var found: [Found] = []
        func add(_ entry: SwitcherEntry, stamp: TimeInterval = 0, path: String = "") {
            guard let match = matchAll(words, title: entry.title, detail: entry.detail, path: path) else { return }
            var entry = entry
            entry.titleHits = match.titleHits
            entry.detailHits = match.detailHits
            found.append(Found(entry: entry, score: match.score, stamp: stamp))
        }

        let shelved = SessionList.shelvedIDs(sessions)
        for session in sessions {
            let archived = shelved.contains(session.id)
            if archived, words.isEmpty { continue }
            let own = waiting(session)
            add(
                SwitcherEntry(
                    kind: .session(session.id), title: SessionList.title(of: session), titleHits: [],
                    detail: names[session.cwd] ?? basename(session.cwd), detailHits: [], waiting: own,
                    status: ShownStatus(of: session, waiting: own), at: session.activeAt ?? session.createdAt,
                    current: session.id == activeID, archived: archived),
                stamp: SessionList.activity(session), path: "\(session.cwd) \(session.agent.rawValue)")
        }

        // New sessions: in the open session's folder at rest, in any folder
        // asked for; a worktree's repository, never the worktree, and never
        // a folder the server found gone.
        let recent = sessions.filter { $0.parentId == nil && !shelved.contains($0.id) }
            .stableSorted { SessionList.activity($0) > SessionList.activity($1) }
        let start = SessionList.startFolderFinder(sessions)
        let gone = SessionList.goneFolders(sessions)
        let open = sessions.first { $0.id == activeID } ?? recent.first
        let asked = words.isEmpty ? (open.map { [$0] } ?? []) : recent
        var folders: [String] = []
        for cwd in asked.map(start) where !gone.contains(cwd) && !folders.contains(cwd) {
            folders.append(cwd)
        }
        let labels = SessionList.folderNames(folders)
        for cwd in folders {
            let label = names[cwd] ?? labels[cwd] ?? basename(cwd)
            for agent in agents {
                add(
                    SwitcherEntry(
                        kind: .new(agent: agent, cwd: cwd),
                        title: "New \(SessionList.agentName(agent)) session in \(label)", titleHits: [], detail: cwd,
                        detailHits: [], waiting: 0, status: nil, at: nil, current: false, archived: false))
            }
        }

        return found.stableSorted { a, b in
            if a.section != b.section { return a.section < b.section }
            if !words.isEmpty, a.score != b.score { return a.score > b.score }
            if a.rank != b.rank { return a.rank < b.rank }
            return a.stamp > b.stamp
        }.map(\.entry)
    }

    // MARK: - Internals

    private struct Found {
        var entry: SwitcherEntry
        var score: Double
        var stamp: TimeInterval

        /// What is found, the new sessions, then what was archived.
        var section: Int {
            if entry.archived { return 2 }
            if case .new = entry.kind { return 1 }
            return 0
        }

        var rank: Int {
            if case .new = entry.kind { return 4 }
            if entry.waiting > 0 { return 0 }
            return entry.status == .running ? 1 : 2
        }
    }

    private struct Matched {
        var score: Double
        var titleHits: [Int]
        var detailHits: [Int]
    }

    /// Every word must be in the title or the detail (or, unmarked, the
    /// full path); the title counts more.
    private static func matchAll(_ words: [String], title: String, detail: String, path: String) -> Matched? {
        var titleHits: Set<Int> = []
        var detailHits: Set<Int> = []
        var score = 0.0
        for word in words {
            let inTitle = fuzzyMatch(title, word)
            let inDetail = fuzzyMatch(detail, word)
            if let inTitle, inDetail.map({ Double(inTitle.score) * 1.2 >= Double($0.score) }) ?? true {
                score += Double(inTitle.score) * 1.2
                titleHits.formUnion(inTitle.hits)
            } else if let inDetail {
                score += Double(inDetail.score)
                detailHits.formUnion(inDetail.hits)
            } else if path.lowercased().contains(word.lowercased()) {
                score += 10
            } else {
                return nil
            }
        }
        return Matched(score: score, titleHits: titleHits.sorted(), detailHits: detailHits.sorted())
    }

    /// Where the needle stands in the hay as one run.
    private static func run(of needle: [String], in hay: [String]) -> Int? {
        guard needle.count <= hay.count else { return nil }
        return (0...hay.count - needle.count).first { at in
            hay[at..<at + needle.count].elementsEqual(needle)
        }
    }

    /// The character at a place starts a word: nothing before it, or
    /// something that is neither a letter nor a digit.
    private static func boundary(_ text: String, _ at: Int) -> Bool {
        guard at > 0 else { return true }
        let before = text[text.index(text.startIndex, offsetBy: at - 1)]
        return !(before.isLetter || before.isNumber)
    }
}
