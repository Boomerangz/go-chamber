import ChamberVM
import ChamberWire
import SwiftUI

struct ServerReportsPresenter: View {
    @Bindable var model: ServerReportsModel
    var body: some View {
        Color.clear.sheet(item: $model.presented) { report in
            ServerReportsPanel(model: model, report: report)
        }
    }
}

private struct ServerReportsPanel: View {
    @Bindable var model: ServerReportsModel
    let report: ServerReport
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack {
                Text(report.rawValue).font(Theme.sans(Theme.Size.title, .semibold))
                Spacer()
                Button("Refresh") { Task { await model.sample(report) } }
                Button("Done") { dismiss() }.keyboardShortcut(.cancelAction)
            }
            Divider()
            ScrollView {
                VStack(alignment: .leading, spacing: 10) {
                    switch report {
                    case .monitor:
                        if let error = model.hostFailure { Text(error).foregroundStyle(Theme.bad) }
                        if let host = model.host {
                            Text("Sampled at \(host.sampledAt.formatted(date: .omitted, time: .standard))")
                            HostResources(host: host, processes: model.processes, sortByMemory: $model.sortByMemory)
                        } else if model.hostFailure == nil {
                            ProgressView()
                        }
                    case .diagnostics:
                        probe("HTTP", model.httpTime, model.httpFailure)
                        probe("WebSocket echo", model.echoTime, model.echoFailure)
                        if let d = model.diagnostics {
                            LabeledContent(
                                "Uptime",
                                value: Duration.seconds(d.uptimeSeconds).formatted(
                                    .units(allowed: [.days, .hours, .minutes, .seconds], width: .abbreviated)))
                            LabeledContent(
                                "Go runtime", value: "\(d.goroutines) goroutines · \(bytes(d.heapBytes)) heap")
                            LabeledContent(
                                "Events",
                                value:
                                    "\(d.events.published) published · \(d.events.persistCalls) writes · \(d.events.persistErrors) errors"
                            )
                            LabeledContent(
                                "Persistence (mean / max)",
                                value: "\(millis(d.events.persistMeanMs)) / \(millis(d.events.persistMaxMs))")
                            LabeledContent(
                                "Lock wait (mean / max)",
                                value: "\(millis(d.events.lockWaitMeanMs)) / \(millis(d.events.lockWaitMaxMs))")
                            Divider()
                            ForEach(d.clis ?? [], id: \.agent) { cli in
                                LabeledContent(
                                    cli.name ?? cli.agent.rawValue,
                                    value: cli.found ? (cli.path ?? "Available") : (cli.hint ?? "Unavailable"))
                            }
                            ForEach(d.terminals ?? [], id: \.id) { shell in
                                Divider()
                                Text("Terminal \(shell.id)").font(Theme.mono())
                                Text(
                                    "\(shell.clients) clients · \(shell.queuedBytes) bytes queued · \(shell.outputBytes) bytes sent · \(shell.unackedOutputBytes ?? 0) unacknowledged · \(shell.laggedClients) lagged"
                                )
                            }
                        }
                    }
                }.frame(maxWidth: .infinity, alignment: .leading).textSelection(.enabled)
            }
        }
        .padding(16).background(Theme.paper)
        .frame(minWidth: 560, idealWidth: 680, minHeight: 350, idealHeight: 510)
        .task(id: report) {
            while !Task.isCancelled {
                await model.sample(report)
                do { try await Task.sleep(for: .seconds(report == .monitor ? 5 : 2)) } catch { return }
            }
        }
    }

    private func probe(_ name: String, _ time: Duration?, _ error: String?) -> some View {
        LabeledContent(
            name,
            value: error ?? time.map {
                millis(Double($0.components.seconds) * 1000 + Double($0.components.attoseconds) / 1e15)
            } ?? "Connecting…")
    }
}

private func millis(_ value: Double) -> String { String(format: "%.1f ms", value) }
private func bytes(_ value: UInt64) -> String {
    ByteCountFormatter.string(fromByteCount: Int64(clamping: value), countStyle: .memory)
}

struct HostResources: View {
    let host: ServerMetrics
    let processes: [ProcessMetrics]
    @Binding var sortByMemory: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 9) {
            LabeledContent("CPU · \(host.cores) logical cores", value: percent(host.cpuPercent))
            LabeledContent("Memory", value: "\(bytes(host.memoryUsed)) / \(bytes(host.memoryTotal))")
            LabeledContent(
                "Load · 1 / 5 / 15 min", value: host.load.map { String(format: "%.2f", $0) }.joined(separator: " / "))
            Divider()
            HStack {
                Text("Top processes").font(Theme.sans(Theme.Size.body, .semibold))
                Spacer()
                Picker("Sort by", selection: $sortByMemory) {
                    Text("CPU").tag(false)
                    Text("Memory").tag(true)
                }.pickerStyle(.segmented).fixedSize()
            }
            if host.processesPartial { Text("Some processes could not be sampled.").foregroundStyle(Theme.ink3) }
            Grid(alignment: .leading, horizontalSpacing: 18, verticalSpacing: 6) {
                GridRow {
                    Text("Process").frame(maxWidth: .infinity, alignment: .leading)
                    Text("PID")
                    Text("CPU")
                    Text("Memory")
                }.foregroundStyle(Theme.ink3)
                ForEach(processes, id: \.pid) { process in
                    GridRow {
                        Text(verbatim: process.name).lineLimit(1)
                        Text(String(process.pid))
                        Text(percent(process.cpuPercent))
                        Text(bytes(process.memoryBytes))
                    }
                }
            }.font(Theme.mono())
        }.padding(4).background(Theme.paper)
    }

    private func percent(_ value: Double?) -> String { value.map { String(format: "%.1f%%", $0) } ?? "—" }
}
