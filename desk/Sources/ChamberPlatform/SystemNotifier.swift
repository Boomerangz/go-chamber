import ChamberCore
import ChamberVM
import ChamberWire
import Foundation
import UserNotifications

/// The window's notices as notifications of this Mac. A newer one replaces
/// an older one of its tag, as on the owner's other devices; choosing one
/// opens its session.
///
/// Outside an app bundle (`swift run`, the tests) the system has no
/// notification centre for the process, and nothing is shown.
@MainActor
public final class SystemNotifier: NSObject, OwnerNotifier {
    /// Told the session of a notice the owner chose.
    public var opened: (@MainActor (SessionID) -> Void)?

    private let centre: UNUserNotificationCenter?
    /// Whether the owner was asked to allow notifications on this run.
    private var asked = false

    override public init() {
        // Asking for the centre of a process that is not an app stops it.
        let isApp = Bundle.main.bundleIdentifier != nil && Bundle.main.bundleURL.pathExtension == "app"
        centre = isApp ? .current() : nil
        super.init()
        centre?.delegate = self
    }

    public func show(_ notice: Notice, aloud: Bool) {
        guard let centre else { return }
        let content = UNMutableNotificationContent()
        content.title = notice.title
        content.body = notice.body
        // The notices of one session stand together in the list.
        content.threadIdentifier = notice.session
        content.userInfo = [sessionKey: notice.session]
        if aloud { content.sound = .default }
        let request = UNNotificationRequest(identifier: notice.tag, content: content, trigger: nil)
        let ask = !asked
        asked = true
        Task {
            // The owner is asked once, when there is something to say; a
            // refusal is theirs to change in System Settings.
            if ask { _ = try? await centre.requestAuthorization(options: [.alert, .sound]) }
            try? await centre.add(request)
        }
    }

    public func withdraw(tag: String) {
        centre?.removePendingNotificationRequests(withIdentifiers: [tag])
        centre?.removeDeliveredNotifications(withIdentifiers: [tag])
    }
}

/// Where a notification keeps the session it is about.
private let sessionKey = "session"

extension SystemNotifier: UNUserNotificationCenterDelegate {
    /// The window decided the owner is not looking at the session: the
    /// notice shows even while the app is in front.
    nonisolated public func userNotificationCenter(
        _ center: UNUserNotificationCenter, willPresent notification: UNNotification,
        withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void
    ) {
        completionHandler([.banner, .list, .sound])
    }

    nonisolated public func userNotificationCenter(
        _ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse,
        withCompletionHandler completionHandler: @escaping () -> Void
    ) {
        let session = response.notification.request.content.userInfo[sessionKey] as? String
        completionHandler()
        guard let session else { return }
        Task { @MainActor in self.opened?(session) }
    }
}
