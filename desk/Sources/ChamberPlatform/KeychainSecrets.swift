import Foundation
import Security

/// Generic passwords of the login Keychain, one per account under the app's
/// service name.
public struct KeychainSecrets: SecretStore {
    public struct Failure: Error, CustomStringConvertible {
        public var status: OSStatus

        public var description: String {
            (SecCopyErrorMessageString(status, nil) as String?) ?? "Keychain error \(status)"
        }
    }

    private let service: String

    public init(service: String = "dev.go-chamber.desk") {
        self.service = service
    }

    public func secret(for account: String) -> String? {
        var query = item(account)
        query[kSecReturnData as String] = true
        query[kSecMatchLimit as String] = kSecMatchLimitOne
        var found: CFTypeRef?
        guard SecItemCopyMatching(query as CFDictionary, &found) == errSecSuccess, let data = found as? Data else {
            return nil
        }
        return String(data: data, encoding: .utf8)
    }

    public func save(_ secret: String, for account: String) throws {
        let value = [kSecValueData as String: Data(secret.utf8)]
        var status = SecItemUpdate(item(account) as CFDictionary, value as CFDictionary)
        if status == errSecItemNotFound {
            status = SecItemAdd(item(account).merging(value) { $1 } as CFDictionary, nil)
        }
        guard status == errSecSuccess else { throw Failure(status: status) }
    }

    private func item(_ account: String) -> [String: Any] {
        [
            kSecClass as String: kSecClassGenericPassword,
            kSecAttrService as String: service,
            kSecAttrAccount as String: account,
        ]
    }
}
