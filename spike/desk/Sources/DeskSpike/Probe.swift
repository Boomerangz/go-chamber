import AppKit
import Carbon.HIToolbox
import Security
import os
import UserNotifications

/// Question 3, run from the hand-assembled .app: notification permission
/// and banner, and a Keychain item, logged to a file so a rebuild can be
/// compared with the first run.
@MainActor final class Probe: NSObject, UNUserNotificationCenterDelegate {
    let logURL: URL
    var lines: [String] = []

    init(log: String) { logURL = URL(fileURLWithPath: log) }

    func log(_ s: String) {
        let line = "\(ISO8601DateFormatter().string(from: Date())) \(s)"
        lines.append(line)
        print(line)
        let text = lines.joined(separator: "\n") + "\n"
        try? text.write(to: logURL, atomically: true, encoding: .utf8)
    }

    nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter, willPresent notification: UNNotification
    ) async -> UNNotificationPresentationOptions { [.banner, .sound, .list] }

    func run(waitForGrant: Double) async {
        log("bundle=\(Bundle.main.bundleIdentifier ?? "nil") path=\(Bundle.main.bundlePath)")
        log("signature: \(signature())")
        keychain()
        let center = UNUserNotificationCenter.current()
        center.delegate = self
        let before = await center.notificationSettings()
        log("notifications before request: \(name(before.authorizationStatus))")
        do {
            let granted = try await center.requestAuthorization(options: [.alert, .sound, .badge])
            log("requestAuthorization returned granted=\(granted)")
        } catch {
            log("requestAuthorization error: \(error)")
        }
        var status = await center.notificationSettings().authorizationStatus
        let deadline = Date().addingTimeInterval(waitForGrant)
        while status == .notDetermined && Date() < deadline {
            try? await Task.sleep(for: .seconds(2))
            status = await center.notificationSettings().authorizationStatus
        }
        log("notifications after request: \(name(status))")
        let content = UNMutableNotificationContent()
        content.title = "go-chamber spike"
        content.body = "Баннер из ad-hoc .app — \(Date().formatted(date: .omitted, time: .standard))"
        content.sound = .default
        do {
            try await center.add(UNNotificationRequest(identifier: UUID().uuidString, content: content, trigger: nil))
            log("notification posted")
        } catch {
            log("notification add error: \(error)")
        }
        try? await Task.sleep(for: .seconds(3))
        let delivered = await center.deliveredNotifications()
        log("delivered notifications in center: \(delivered.count)")
        log("done")
    }

    func name(_ s: UNAuthorizationStatus) -> String {
        switch s {
        case .notDetermined: "notDetermined"
        case .denied: "denied"
        case .authorized: "authorized"
        case .provisional: "provisional"
        case .ephemeral: "ephemeral"
        @unknown default: "unknown(\(s.rawValue))"
        }
    }

    func signature() -> String {
        var code: SecStaticCode?
        guard SecStaticCodeCreateWithPath(Bundle.main.bundleURL as CFURL, [], &code) == errSecSuccess, let code else {
            return "?"
        }
        var info: CFDictionary?
        SecCodeCopySigningInformation(code, SecCSFlags(rawValue: kSecCSSigningInformation), &info)
        let dict = info as? [String: Any] ?? [:]
        let cdhash = (dict[kSecCodeInfoUnique as String] as? Data)?.map { String(format: "%02x", $0) }.joined() ?? "?"
        return "identifier=\(dict[kSecCodeInfoIdentifier as String] ?? "?") cdhash=\(cdhash.prefix(16))…"
    }

    /// Reads, else creates, one item in the login keychain and one in the
    /// data-protection keychain. A read that needs the user's approval would
    /// block, so it runs off the main thread with a timeout.
    func keychain() {
        for dataProtection in [false, true] {
            let label = dataProtection ? "data-protection keychain" : "login keychain"
            let result = Self.withTimeout(10) { Self.readOrCreate(dataProtection: dataProtection) }
            log("\(label): \(result ?? "blocked for 10 s (an access prompt is likely on screen)")")
        }
    }

    nonisolated static func readOrCreate(dataProtection: Bool) -> String {
        var base: [String: Any] = [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: "dev.go-chamber.desk-spike",
            kSecAttrAccount as String: "token",
        ]
        if dataProtection { base[kSecUseDataProtectionKeychain as String] = true }
        var query = base
        query[kSecReturnData as String] = true
        query[kSecReturnAttributes as String] = true
        var out: CFTypeRef?
        let read = SecItemCopyMatching(query as CFDictionary, &out)
        if read == errSecSuccess, let dict = out as? [String: Any], let data = dict[kSecValueData as String] as? Data {
            let created = dict[kSecAttrCreationDate as String] as? Date
            return "read OK value=\(String(decoding: data, as: UTF8.self)) created=\(created.map { "\($0)" } ?? "?")"
        }
        var add = base
        add[kSecValueData as String] = Data("spike-\(Int(Date().timeIntervalSince1970))".utf8)
        let status = SecItemAdd(add as CFDictionary, nil)
        return "read status \(read) (\(SecCopyErrorMessageString(read, nil) ?? "" as CFString)); add status \(status) (\(SecCopyErrorMessageString(status, nil) ?? "" as CFString))"
    }

    nonisolated static func withTimeout(_ seconds: Double, _ body: @escaping @Sendable () -> String) -> String? {
        let box = ResultBox()
        let done = DispatchSemaphore(value: 0)
        DispatchQueue.global().async {
            box.set(body())
            done.signal()
        }
        return done.wait(timeout: .now() + seconds) == .success ? box.get() : nil
    }
}

final class ResultBox: Sendable {
    private let value = OSAllocatedUnfairLock<String?>(initialState: nil)
    func set(_ v: String) { value.withLock { $0 = v } }
    func get() -> String? { value.withLock { $0 } }
}

/// What a Cmd+key chord produces under each installed layout: if the
/// Russian layout maps Cmd+physical-K to "k", menus match it natively.
func commandKeyMapping() -> [String] {
    var out: [String] = []
    let filter = [kTISPropertyInputSourceType as String: kTISTypeKeyboardLayout as String] as CFDictionary
    guard let list = TISCreateInputSourceList(filter, true)?.takeRetainedValue() as? [TISInputSource] else { return out }
    for source in list {
        guard let idPtr = TISGetInputSourceProperty(source, kTISPropertyInputSourceID) else { continue }
        let id = Unmanaged<CFString>.fromOpaque(idPtr).takeUnretainedValue() as String
        guard id == "com.apple.keylayout.Russian" || id == "com.apple.keylayout.US" || id == "com.apple.keylayout.ABC" else { continue }
        guard let dataPtr = TISGetInputSourceProperty(source, kTISPropertyUnicodeKeyLayoutData) else { continue }
        let data = Unmanaged<CFData>.fromOpaque(dataPtr).takeUnretainedValue() as Data
        var row: [String] = []
        for (name, code) in [("K", 40), ("C", 8), ("V", 9), ("F", 3), ("A", 0)] {
            func translate(_ mods: Int) -> String {
                data.withUnsafeBytes { raw -> String in
                    let layout = raw.bindMemory(to: UCKeyboardLayout.self).baseAddress!
                    var dead: UInt32 = 0
                    var chars = [UniChar](repeating: 0, count: 4)
                    var length = 0
                    UCKeyTranslate(
                        layout, UInt16(code), UInt16(kUCKeyActionDown), UInt32((mods >> 8) & 0xFF), UInt32(LMGetKbdType()),
                        OptionBits(kUCKeyTranslateNoDeadKeysBit), &dead, 4, &length, &chars)
                    return String(utf16CodeUnits: chars, count: length)
                }
            }
            row.append("\(name): plain=\(translate(0)) ⌘=\(translate(cmdKey))")
        }
        out.append("\(id): " + row.joined(separator: ", "))
    }
    return out
}
