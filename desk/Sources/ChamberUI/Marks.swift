import ChamberCore
import ChamberWire
import SwiftUI

/// A session's state as the form of a small square: solid for running (it
/// breathes) and for waiting (it holds still), hollow at rest, struck when
/// interrupted, dashed when detached. State never takes a hue.
struct StateMark: View {
    let status: ShownStatus
    @Environment(\.marksHoldStill) private var still
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var dimmed = false

    private static let side: CGFloat = 7

    var body: some View {
        mark
            .frame(width: Self.side, height: Self.side)
            .opacity(dimmed ? 0.4 : 1)
            .onAppear {
                guard status == .running, !still, !reduceMotion else { return }
                withAnimation(.easeInOut(duration: 1.2).repeatForever(autoreverses: true)) { dimmed = true }
            }
            .help(status.word)
            .accessibilityLabel(status.word)
    }

    @ViewBuilder private var mark: some View {
        let square = RoundedRectangle(cornerRadius: 1)
        switch status {
        case .running, .waiting:
            square.fill(Theme.ink)
        case .detached:
            square.strokeBorder(Theme.ink3, style: StrokeStyle(lineWidth: 1, dash: [2, 1.5]))
        case .interrupted:
            square.strokeBorder(Theme.ink, lineWidth: 1).overlay { Slash().stroke(Theme.ink, lineWidth: 1) }
        case .done, .failed:
            square.strokeBorder(Theme.ink, lineWidth: 1)
        case .idle, .other:
            square.strokeBorder(Theme.ink3, lineWidth: 1)
        }
    }
}

/// The diagonal of an interrupted mark, bottom left to top right.
private struct Slash: Shape {
    func path(in rect: CGRect) -> Path {
        var path = Path()
        path.move(to: CGPoint(x: rect.minX, y: rect.maxY))
        path.addLine(to: CGPoint(x: rect.maxX, y: rect.minY))
        return path
    }
}

/// How many things wait for the owner: a number in an amber square, the one
/// amber in a list.
struct WaitingCount: View {
    let count: Int

    var body: some View {
        Text("\(count)")
            .font(Theme.sans(Theme.Size.mark))
            .foregroundStyle(Theme.paper)
            .padding(.horizontal, 4)
            .frame(minWidth: 18, minHeight: 18)
            .background(RoundedRectangle(cornerRadius: Theme.corner).fill(Theme.req))
            .help("Waiting for you")
            .accessibilityLabel("\(count) waiting for you")
    }
}

/// Work on its way: the system's one round shape, a ring open on one side.
struct BusyRing: View {
    @Environment(\.marksHoldStill) private var still
    @State private var turned = false

    var body: some View {
        Circle()
            .trim(from: 0, to: 0.75)
            .stroke(lineWidth: 2)
            .frame(width: 10, height: 10)
            .rotationEffect(.degrees(turned ? 360 : 0))
            .padding(1)
            .onAppear {
                guard !still else { return }
                withAnimation(.linear(duration: 0.8).repeatForever(autoreverses: false)) { turned = true }
            }
    }
}

/// An agent's mark in a list: quiet ink, or the agent's hue when the owner
/// asked for colour.
struct AgentIcon: View {
    let agent: AgentKind
    @Environment(\.look) private var look

    var body: some View {
        AgentGlyph(agent: agent)
            .fill((look.agentHues ? Theme.hue(of: agent) : nil) ?? Theme.ink3, style: FillStyle(eoFill: true))
    }
}

/// An agent's silhouette: recognisable without colour, never a logo in a box.
struct AgentGlyph: Shape {
    let agent: AgentKind

    func path(in rect: CGRect) -> Path {
        var path = Path()
        let scale = min(rect.width, rect.height) / 24
        for polygon in Self.outlines(of: agent) {
            let points = polygon.map { CGPoint(x: rect.minX + $0.0 * scale, y: rect.minY + $0.1 * scale) }
            path.addLines(points)
            path.closeSubpath()
        }
        return path
    }

    /// Outlines on a 24-point grid, the same as the web client draws. Inner
    /// outlines cut holes (even-odd).
    private static func outlines(of agent: AgentKind) -> [[(CGFloat, CGFloat)]] {
        switch agent {
        case .claude:
            [
                [
                    (12, 1.5), (13.8, 7), (17.8, 3), (16.4, 8.5), (21.9, 7.1), (17.9, 11.1), (23, 13), (17.5, 14.5),
                    (21.5, 18.5), (16, 17.1), (17.4, 22.6), (13.4, 18.6), (12, 24), (10.2, 18.6), (6.2, 22.6),
                    (7.6, 17.1), (2.1, 18.5), (6.1, 14.5), (0.5, 13), (6.1, 11.1), (2.1, 7.1), (7.6, 8.5), (6.2, 3),
                    (10.2, 7),
                ]
            ]
        case .codex:
            [
                [(12, 2), (21, 7), (21, 17), (12, 22), (3, 17), (3, 7)],
                [(12, 5.1), (6, 8.4), (6, 15.6), (12, 18.9), (18, 15.6), (18, 8.4)],
                [(12, 7.4), (15.9, 9.6), (15.9, 14.4), (12, 16.6), (8.1, 14.4), (8.1, 9.6)],
            ]
        case .native:
            [[(4, 20), (4, 4), (8, 4), (16, 15), (16, 4), (20, 4), (20, 20), (16, 20), (8, 9), (8, 20)]]
        default:
            [
                [(3, 4), (11, 4), (11, 12), (3, 12)], [(13, 4), (21, 4), (21, 12), (13, 12)],
                [(3, 14), (11, 14), (11, 20), (3, 20)], [(13, 14), (21, 14), (21, 20), (13, 20)],
            ]
        }
    }
}
