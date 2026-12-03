import AppKit

/// Follows the links of a text view itself. What an agent wrote is never
/// handed to the system as it is: a text view left alone opens whatever a
/// link says, in whatever program takes it.
@MainActor
final class LinkFollower: NSObject, NSTextViewDelegate {
    /// Called with a link as it was written.
    var follow: ((String) -> Void)?

    func textView(_ textView: NSTextView, clickedOnLink link: Any, at charIndex: Int) -> Bool {
        if let written = link as? String {
            follow?(written)
        } else if let address = link as? URL {
            follow?(address.absoluteString)
        }
        return true
    }
}
