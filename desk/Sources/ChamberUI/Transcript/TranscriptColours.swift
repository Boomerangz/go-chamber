import ChamberCore
import Foundation

struct FencedCode: Sendable {
    let text: String
    let language: String
    let offset: Int
}

/// Token ranges use the same UTF-16 coordinates as the document. Only the
/// final attribute edit needs AppKit's main actor.
private actor FenceScanner {
    private final class Tokens {
        let spans: [CodeSpan]
        init(_ spans: [CodeSpan]) { self.spans = spans }
    }

    private let cache = NSCache<NSString, Tokens>()

    init() { cache.totalCostLimit = 2 * 1024 * 1024 }

    func scan(_ blocks: [FencedCode]) -> [CodeSpan] {
        var result: [CodeSpan] = []
        for block in blocks {
            guard !Task.isCancelled else { return [] }
            let key = (block.language + "\u{0}" + block.text) as NSString
            let tokens: Tokens
            if let known = cache.object(forKey: key) {
                tokens = known
            } else {
                tokens = Tokens(CodePaint.spans(of: block.text, in: block.language) ?? [])
                cache.setObject(
                    tokens, forKey: key, cost: key.length * 2 + tokens.spans.count * MemoryLayout<CodeSpan>.stride)
            }
            for span in tokens.spans {
                let range = (block.offset + span.range.lowerBound)..<(block.offset + span.range.upperBound)
                result.append(CodeSpan(range: range, tone: span.tone))
            }
        }
        return result
    }
}

@MainActor
final class TranscriptColours {
    private let scanner = FenceScanner()
    private var tasks: [String: Task<Void, Never>] = [:]

    func isPending(_ id: String) -> Bool { tasks[id] != nil }

    func cancel(_ id: String) { tasks.removeValue(forKey: id)?.cancel() }

    func schedule(_ blocks: [FencedCode], for id: String, apply: @escaping ([CodeSpan]) -> Void) {
        cancel(id)
        guard !blocks.isEmpty else { return }
        tasks[id] = Task { [weak self, scanner] in
            let spans = await scanner.scan(blocks)
            guard let self, !Task.isCancelled else { return }
            tasks.removeValue(forKey: id)
            apply(spans)
        }
    }

    func settle() async {
        while let task = tasks.values.first { await task.value }
    }
}
