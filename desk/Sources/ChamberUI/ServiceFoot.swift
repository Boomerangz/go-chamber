import AppKit
import ChamberCore
import ChamberVM
import ChamberWire
import SwiftUI

/// Under the list: who is signed in to the agents, and how much of their
/// subscription limits is used. Nothing is shown until the server was asked.
struct ServiceFoot: View {
    let accounts: AccountsModel
    let quotas: QuotasModel
    /// nil follows the clock.
    var now: Date?

    /// There is something to say.
    static func speaks(_ accounts: AccountsModel, _ quotas: QuotasModel) -> Bool {
        !accounts.agents.isEmpty || quotas.status != .idle || !quotas.snapshots.isEmpty
    }

    var body: some View {
        // A foot that fits stands as it is; a longer one scrolls.
        ViewThatFits(in: .vertical) {
            lines
            ScrollView { lines }
        }
    }

    private var lines: some View {
        @Bindable var accounts = accounts
        return VStack(alignment: .leading, spacing: 7) {
            if !accounts.lines.isEmpty || accounts.failure != nil {
                DisclosureGroup(isExpanded: $accounts.isExpanded) {
                    VStack(alignment: .leading, spacing: 7) {
                        if let failure = accounts.failure {
                            FootFailure(text: failure) { Task { await accounts.retry() } }
                        }
                        ForEach(accounts.lines) { AccountRow(line: $0, model: accounts) }
                    }
                } label: {
                    Text(accounts.failure != nil || accounts.anyFailed ? "Accounts · needs attention" : "Accounts")
                }
            }
            if let now {
                QuotaLines(model: quotas, quiet: accounts.anyFailed, now: now)
            } else {
                // "resets in 12m" must not freeze.
                TimelineView(.periodic(from: .now, by: 60)) {
                    QuotaLines(model: quotas, quiet: accounts.anyFailed, now: $0.date)
                }
            }
        }
        .font(Theme.sans(Theme.Size.meta))
        .foregroundStyle(Theme.ink3)
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, 14)
        .padding(.vertical, 9)
    }
}

/// Gives its content the height it asks for, up to a limit: a frame with
/// a greatest height would take all of it.
struct UpTo: Layout {
    let height: CGFloat

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        guard let content = subviews.first else { return .zero }
        let asked = content.sizeThatFits(ProposedViewSize(width: proposal.width, height: nil))
        return CGSize(width: proposal.width ?? asked.width, height: min(asked.height, height))
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        subviews.first?.place(at: bounds.origin, proposal: ProposedViewSize(bounds.size))
    }
}

/// What could not be read, in red, with a way to try again beside it.
private struct FootFailure: View {
    let text: String
    let retry: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 5) {
            Text(text).foregroundStyle(Theme.bad).fixedSize(horizontal: false, vertical: true)
            Button("Retry", action: retry).buttonStyle(ChamberButton(.plain, small: true))
        }
    }
}

/// One agent's account: who is signed in, or the way to sign in.
private struct AccountRow: View {
    let line: AccountLine
    let model: AccountsModel

    var body: some View {
        VStack(alignment: .leading, spacing: 5) {
            if let checking = line.checking {
                HStack(spacing: 7) {
                    BusyRing()
                    Text(checking)
                }
            } else if let missing = line.missing {
                Text(missing).foregroundStyle(Theme.ink2)
                if let install = line.install {
                    (Text("install: ") + Text(install).font(Theme.mono(Theme.Size.mark)))
                        .textSelection(.enabled)
                        .fixedSize(horizontal: false, vertical: true)
                }
            } else {
                known
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("\(line.name) account")
    }

    @ViewBuilder private var known: some View {
        if let providers = line.providers {
            named(providers, between: " · ")
        }
        if let hint = line.hint {
            Text(hint).font(Theme.sans(Theme.Size.label)).fixedSize(horizontal: false, vertical: true)
        }
        if line.refreshes {
            Button("Refresh providers") { Task { await model.check(line.agent) } }
                .buttonStyle(ChamberButton(.plain, small: true))
        }
        if let status = line.status {
            named(status, between: " ")
        }
        if let offer = line.offer {
            HStack(spacing: 6) {
                if line.expired { Text("Code expired ·") }
                Button(offer) { Task { await model.signIn(line.agent) } }
                    .buttonStyle(ChamberButton(.plain, small: true))
                    .disabled(line.busy)
            }
        }
        if let challenge = line.challenge {
            DeviceCode(name: line.name, challenge: challenge, copied: line.copied) {
                NSPasteboard.general.clearContents()
                NSPasteboard.general.setString(challenge.userCode, forType: .string)
                model.codeCopied(line.agent)
            } cancel: {
                model.cancel(line.agent)
            }
        }
        if let error = line.error {
            Text(error).foregroundStyle(Theme.bad).fixedSize(horizontal: false, vertical: true)
        }
    }

    /// The agent's name in ink before what is said of it.
    private func named(_ words: String, between: String) -> some View {
        (Text(line.name).font(Theme.sans(Theme.Size.meta, .medium)).foregroundStyle(Theme.ink2)
            + Text(between + words))
            .lineLimit(2)
            .truncationMode(.middle)
            .fixedSize(horizontal: false, vertical: true)
            .help("\(line.name)\(between)\(words)")
    }
}

/// The code to enter on the provider's page, the page, and the wait.
private struct DeviceCode: View {
    let name: String
    let challenge: LoginChallenge
    let copied: Bool
    let copy: () -> Void
    let cancel: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(name).font(Theme.sans(Theme.Size.meta, .medium)).foregroundStyle(Theme.ink2)
                + Text(" · enter code")
            HStack(spacing: 6) {
                Text(challenge.userCode)
                    .font(Theme.mono(Theme.Size.small))
                    .foregroundStyle(Theme.ink)
                    .textSelection(.enabled)
                Button(action: copy) {
                    Image(systemName: copied ? "checkmark" : "doc.on.doc")
                        .font(.system(size: 10, weight: .medium))
                        .frame(width: 22, height: 22)
                        .contentShape(Rectangle())
                }
                .buttonStyle(QuietLink())
                .help("Copy code")
                .accessibilityLabel("Copy code")
                if copied { Text("copied") }
            }
            HStack(spacing: 4) {
                Text("at")
                // Only a web page is opened; anything else is shown to be read.
                if let page = URL(string: challenge.url), ["https", "http"].contains(page.scheme?.lowercased() ?? "") {
                    Link(challenge.url, destination: page)
                        .foregroundStyle(Theme.act)
                        .lineLimit(1)
                        .truncationMode(.middle)
                        .help(challenge.url)
                } else {
                    Text(challenge.url).textSelection(.enabled).lineLimit(1).truncationMode(.middle)
                }
            }
            HStack(spacing: 7) {
                BusyRing()
                Text("waiting for sign-in")
                Button("Cancel", action: cancel).buttonStyle(QuietLink())
            }
        }
        .padding(.horizontal, 9)
        .padding(.vertical, 7)
        .frame(maxWidth: .infinity, alignment: .leading)
        .overlay(RoundedRectangle(cornerRadius: Theme.corner).strokeBorder(Theme.rule, lineWidth: 1))
    }
}

/// The quotas: a line for each agent, and under it every window when the
/// lines are unfolded.
private struct QuotaLines: View {
    let model: QuotasModel
    /// The accounts' failure speaks for the quotas too.
    let quiet: Bool
    let now: Date
    @Environment(\.calendar) private var calendar

    var body: some View {
        if model.snapshots.isEmpty {
            switch model.status {
            case .idle:
                EmptyView()
            case .loading:
                HStack(spacing: 7) {
                    BusyRing()
                    Text("loading quotas…")
                }
            case .failed:
                if !quiet, let failure = model.loadFailure {
                    FootFailure(text: failure) { Task { await model.load() } }
                }
            case .ready:
                HStack(spacing: 4) {
                    Text("no quotas reported yet")
                    RefreshButton(model: model, agents: [.claude, .codex], label: "Refresh quotas")
                }
                refusal
            }
        } else {
            folded
            if model.isOpen { cards }
        }
    }

    private var folded: some View {
        Button {
            model.isOpen.toggle()
        } label: {
            HStack(alignment: .top, spacing: 6) {
                VStack(alignment: .leading, spacing: 5) {
                    ForEach(model.briefs(now: now)) { BriefLine(brief: $0) }
                }
                Spacer(minLength: 0)
                Image(systemName: "chevron.down")
                    .font(.system(size: 9, weight: .medium))
                    .rotationEffect(.degrees(model.isOpen ? 180 : 0))
                    .frame(height: 16)
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help(model.isOpen ? "Hide the windows" : "Show every window")
        .accessibilityLabel("Quotas")
        .accessibilityValue(
            model.briefs(now: now).map { "\($0.name) \($0.percent), \($0.when)" }.joined(separator: "; ")
        )
        .accessibilityAddTraits(model.isOpen ? .isSelected : [])
    }

    private var cards: some View {
        VStack(alignment: .leading, spacing: 10) {
            ForEach(model.cards(now: now, calendar: calendar)) { QuotaCardView(card: $0, model: model) }
            refusal
        }
        .padding(.top, 3)
    }

    @ViewBuilder private var refusal: some View {
        if let refusal = model.refusal {
            Text(refusal).foregroundStyle(Theme.bad).fixedSize(horizontal: false, vertical: true)
        }
    }
}

/// One agent in the folded line: its glyph, the bar of its fullest
/// window, the number, and the window with its reset.
private struct BriefLine: View {
    let brief: QuotaBrief

    var body: some View {
        HStack(spacing: 7) {
            AgentIcon(agent: brief.agent)
                .frame(width: 12, height: 12)
                .help(brief.name)
            QuotaBar(fill: brief.fill, level: brief.level).frame(width: 36)
            Text(brief.percent)
                .foregroundStyle(Theme.ink)
                .monospacedDigit()
                .help(brief.fill == nil ? Quotas.staleHelp : "")
            Text(brief.when).lineLimit(1).truncationMode(.tail)
        }
        .frame(height: 16)
    }
}

/// One agent's windows.
private struct QuotaCardView: View {
    let card: QuotaCard
    let model: QuotasModel

    var body: some View {
        VStack(alignment: .leading, spacing: 9) {
            HStack(spacing: 5) {
                Text(card.name).font(Theme.sans(Theme.Size.meta, .medium)).foregroundStyle(Theme.ink)
                if let plan = card.plan {
                    Text("· \(plan.lowercased())").font(Theme.sans(Theme.Size.label))
                }
                Spacer(minLength: 0)
                if let age = card.age {
                    Text(age).font(Theme.sans(Theme.Size.label)).lineLimit(1)
                }
                RefreshButton(model: model, agents: [card.agent], label: card.refresh)
            }
            ForEach(card.windows) { window in
                VStack(alignment: .leading, spacing: 4) {
                    HStack {
                        Text(window.label).foregroundStyle(Theme.ink2)
                        Spacer(minLength: 0)
                        Text(window.percent)
                            .foregroundStyle(Theme.ink)
                            .monospacedDigit()
                            .help(window.stale ? Quotas.staleHelp : "")
                    }
                    QuotaBar(fill: window.fill, level: window.level)
                    if let note = window.note {
                        Text(note).font(Theme.sans(Theme.Size.label))
                    }
                }
            }
        }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("\(card.name) quotas")
    }
}

/// A 4px meter: ink on deep paper, amber near the limit and red at it.
private struct QuotaBar: View {
    let fill: Double?
    let level: QuotaLevel

    var body: some View {
        GeometryReader { room in
            ZStack(alignment: .leading) {
                Rectangle().fill(Theme.paper3)
                if let fill {
                    Rectangle().fill(colour).frame(width: (room.size.width * fill).rounded())
                }
                Rectangle().strokeBorder(Theme.rule, lineWidth: 1)
            }
        }
        .frame(height: 4)
        .accessibilityHidden(true)
    }

    private var colour: Color {
        switch level {
        case .low: Theme.ink
        case .mid: Theme.reqMark
        case .high: Theme.bad
        }
    }
}

/// Asks agents for fresh numbers; it turns while they are asked.
private struct RefreshButton: View {
    let model: QuotasModel
    let agents: [AgentKind]
    let label: String

    var body: some View {
        let busy = !model.refreshing.isDisjoint(with: agents)
        Button {
            Task { await model.refresh(agents) }
        } label: {
            Group {
                if busy {
                    BusyRing()
                } else {
                    Image(systemName: "arrow.clockwise").font(.system(size: 10, weight: .medium))
                }
            }
            .frame(width: 22, height: 22)
            .contentShape(Rectangle())
        }
        .buttonStyle(QuietLink())
        .help(busy ? "Refreshing…" : "Refresh")
        .accessibilityLabel(label)
    }
}
