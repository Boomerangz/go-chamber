import Darwin
import Foundation

enum Metrics {
    /// Physical footprint (what Activity Monitor calls Memory), in MiB.
    static func footprintMiB() -> Double {
        var info = task_vm_info_data_t()
        var count = mach_msg_type_number_t(MemoryLayout<task_vm_info_data_t>.size / MemoryLayout<integer_t>.size)
        let kr = withUnsafeMutablePointer(to: &info) {
            $0.withMemoryRebound(to: integer_t.self, capacity: Int(count)) {
                task_info(mach_task_self_, task_flavor_t(TASK_VM_INFO), $0, &count)
            }
        }
        return kr == KERN_SUCCESS ? Double(info.phys_footprint) / 1_048_576 : -1
    }

    /// Resident set size in MiB.
    static func rssMiB() -> Double {
        var info = task_vm_info_data_t()
        var count = mach_msg_type_number_t(MemoryLayout<task_vm_info_data_t>.size / MemoryLayout<integer_t>.size)
        let kr = withUnsafeMutablePointer(to: &info) {
            $0.withMemoryRebound(to: integer_t.self, capacity: Int(count)) {
                task_info(mach_task_self_, task_flavor_t(TASK_VM_INFO), $0, &count)
            }
        }
        return kr == KERN_SUCCESS ? Double(info.resident_size) / 1_048_576 : -1
    }

    /// User + system CPU seconds used by this process.
    static func cpuSeconds() -> Double {
        var usage = rusage()
        getrusage(RUSAGE_SELF, &usage)
        let u = Double(usage.ru_utime.tv_sec) + Double(usage.ru_utime.tv_usec) / 1e6
        let s = Double(usage.ru_stime.tv_sec) + Double(usage.ru_stime.tv_usec) / 1e6
        return u + s
    }

    static func now() -> Double { Double(DispatchTime.now().uptimeNanoseconds) / 1e9 }

    struct Summary: CustomStringConvertible {
        var count: Int, p50: Double, p95: Double, p99: Double, max: Double, mean: Double
        var description: String {
            String(format: "n=%d mean=%.2fms p50=%.2fms p95=%.2fms p99=%.2fms max=%.2fms", count, mean, p50, p95, p99, max)
        }
        var json: [String: Double] { ["n": Double(count), "mean": mean, "p50": p50, "p95": p95, "p99": p99, "max": max] }
    }

    /// Percentiles of durations given in seconds, reported in milliseconds.
    static func summary(_ seconds: [Double]) -> Summary {
        let ms = seconds.map { $0 * 1000 }.sorted()
        guard !ms.isEmpty else { return Summary(count: 0, p50: 0, p95: 0, p99: 0, max: 0, mean: 0) }
        func p(_ q: Double) -> Double { ms[min(ms.count - 1, Int(Double(ms.count) * q))] }
        return Summary(count: ms.count, p50: p(0.5), p95: p(0.95), p99: p(0.99), max: ms.last!, mean: ms.reduce(0, +) / Double(ms.count))
    }
}
