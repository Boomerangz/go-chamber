import AppKit
import SpikeMarkdown
import SpikeTranscript

/// Question 2: the transcript variants under load. Opens a real window,
/// loads `blocks` finished blocks, streams 50 deltas/s into a live message,
/// scrolls, selects and copies, then idles; prints one JSON object.
@MainActor final class Bench {
    let variant: String
    let blocks: Int
    let seconds: Int
    let highlight: Bool
    var stalls: [Double] = []
    var lastTick = Metrics.now()
    var monitor: Timer?

    init(variant: String, blocks: Int, seconds: Int, highlight: Bool) {
        self.variant = variant
        self.blocks = blocks
        self.seconds = seconds
        self.highlight = highlight
    }

    /// Main-thread lateness: a 100 Hz timer records how late each tick is.
    func startMonitor() {
        lastTick = Metrics.now()
        let timer = Timer(timeInterval: 0.01, repeats: true) { _ in
            MainActor.assumeIsolated {
                let now = Metrics.now()
                self.stalls.append(max(0, now - self.lastTick - 0.01))
                self.lastTick = now
            }
        }
        RunLoop.main.add(timer, forMode: .common)
        monitor = timer
    }

    func sleep(_ s: Double) async { try? await Task.sleep(for: .seconds(s)) }

    func run() async -> [String: Any] {
        var out: [String: Any] = ["variant": variant, "blocks": blocks]
        let baseline = Metrics.footprintMiB()
        out["footprintStartMiB"] = baseline

        let window = NSWindow(
            contentRect: NSRect(x: 80, y: 80, width: 900, height: 900), styleMask: [.titled, .resizable, .closable],
            backing: .buffered, defer: false)
        window.title = "Bench \(variant)"
        let transcript: any Transcript = variant == "A" ? RowTranscript() : DocumentTranscript()
        transcript.scrollView.frame = window.contentView!.bounds
        transcript.scrollView.autoresizingMask = [.width, .height]
        window.contentView!.addSubview(transcript.scrollView)
        window.makeKeyAndOrderFront(nil)
        NSApp.activate(ignoringOtherApps: true)
        await sleep(0.5)

        var t0 = Metrics.now()
        let rendered = MarkdownRenderer.document(Corpus.markdown(blocks: blocks))
        out["parseRenderMs"] = (Metrics.now() - t0) * 1000
        out["renderedBlocks"] = rendered.count
        t0 = Metrics.now()
        transcript.load(rendered)
        window.displayIfNeeded()
        out["loadAndFirstFrameMs"] = (Metrics.now() - t0) * 1000
        t0 = Metrics.now()
        scrollToBottom(transcript)
        window.displayIfNeeded()
        out["scrollToBottomMs"] = (Metrics.now() - t0) * 1000
        await sleep(1)
        out["footprintLoadedMiB"] = Metrics.footprintMiB()
        out["rssLoadedMiB"] = Metrics.rssMiB()

        // Streaming: 50 deltas per second into the last block.
        startMonitor()
        transcript.beginLive()
        var updates: [Double] = []
        let cpu0 = Metrics.cpuSeconds()
        let wall0 = Metrics.now()
        for i in 0..<(seconds * 50) {
            let start = Metrics.now()
            transcript.appendLive(Corpus.delta(i))
            window.displayIfNeeded()
            updates.append(Metrics.now() - start)
            let next = wall0 + Double(i + 1) * 0.02
            let wait = next - Metrics.now()
            if wait > 0 { await sleep(wait) }
        }
        let wall = Metrics.now() - wall0
        out["streamCpuPercent"] = (Metrics.cpuSeconds() - cpu0) / wall * 100
        out["streamUpdate"] = Metrics.summary(updates).json
        out["streamMainStall"] = Metrics.summary(stalls).json
        out["streamStillAtBottom"] = transcript.isAtBottom
        transcript.endLive()
        out["footprintAfterStreamMiB"] = Metrics.footprintMiB()

        // Scrolling: 600 frames of 40 px upwards, then 40 random jumps.
        stalls = []
        var frames: [Double] = []
        let clip = transcript.scrollView.contentView
        let docHeightBefore = transcript.scrollView.documentView?.frame.height ?? 0
        for _ in 0..<600 {
            let start = Metrics.now()
            var origin = clip.bounds.origin
            origin.y = max(0, origin.y - 40)
            clip.scroll(to: origin)
            transcript.scrollView.reflectScrolledClipView(clip)
            window.displayIfNeeded()
            frames.append(Metrics.now() - start)
            await sleep(0.001)
        }
        out["scrollFrame"] = Metrics.summary(frames).json
        out["scrollFramesOver16ms"] = frames.filter { $0 > 1.0 / 60 }.count
        var jumps: [Double] = []
        var rng = SystemRandomNumberGenerator()
        for _ in 0..<40 {
            let start = Metrics.now()
            let height = transcript.scrollView.documentView?.frame.height ?? 0
            clip.scroll(to: NSPoint(x: 0, y: Double.random(in: 0...max(0, height - clip.bounds.height), using: &rng)))
            transcript.scrollView.reflectScrolledClipView(clip)
            window.displayIfNeeded()
            jumps.append(Metrics.now() - start)
            await sleep(0.01)
        }
        out["scrollJump"] = Metrics.summary(jumps).json
        out["scrollMainStall"] = Metrics.summary(stalls).json
        let docHeightAfter = transcript.scrollView.documentView?.frame.height ?? 0
        out["documentHeightPx"] = ["beforeScroll": docHeightBefore, "afterScroll": docHeightAfter]

        // Selection across blocks and copy.
        t0 = Metrics.now()
        transcript.selectBlocks(10, 13)
        let copied = transcript.copySelection() ?? ""
        out["copy4BlocksMs"] = (Metrics.now() - t0) * 1000
        out["copy4BlocksSample"] = String(copied.prefix(160))
        t0 = Metrics.now()
        transcript.selectBlocks(0, rendered.count - 1)
        let all = transcript.copySelection() ?? ""
        out["copyAllMs"] = (Metrics.now() - t0) * 1000
        out["copyAllChars"] = all.count

        if highlight {
            stalls = []
            t0 = Metrics.now()
            let highlighter = CodeHighlighter()
            transcript.highlightCode(using: highlighter)
            // Wait until main-thread work from highlighting settles.
            await sleep(15)
            out["highlightWindowS"] = Metrics.now() - t0
            out["highlightMainStall"] = Metrics.summary(stalls).json
        }

        // Idle: nothing changes for 10 s.
        stalls = []
        let idleCpu0 = Metrics.cpuSeconds()
        let idleWall0 = Metrics.now()
        monitor?.invalidate()
        await sleep(10)
        out["idleCpuPercent"] = (Metrics.cpuSeconds() - idleCpu0) / (Metrics.now() - idleWall0) * 100
        out["footprintEndMiB"] = Metrics.footprintMiB()
        out["rssEndMiB"] = Metrics.rssMiB()
        if let doc = transcript as? DocumentTranscript { out["fellBackToTextKit1"] = doc.fellBackToTextKit1 }
        if let rows = transcript as? RowTranscript { out["rowHeightComputations"] = rows.heightComputations }
        return out
    }

    func scrollToBottom(_ t: any Transcript) {
        if let doc = t as? DocumentTranscript {
            doc.scrollToBottom()
        } else if let rows = t as? RowTranscript {
            rows.tableView.scrollRowToVisible(rows.tableView.numberOfRows - 1)
        }
    }
}
