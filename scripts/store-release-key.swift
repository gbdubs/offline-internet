// Setup only. Store credentials in the specified file keychain without passing
// them on the command line or writing private key files.
import CryptoKit
import Foundation
import Security

func check(_ status: OSStatus) throws {
    if status != errSecSuccess { throw NSError(domain: NSOSStatusErrorDomain, code: Int(status)) }
}

do {
    let args = CommandLine.arguments
    var keychain: SecKeychain?
    try check(SecKeychainOpen(args[1], &keychain))
    let service = args[2]
    let value: Data
    var publicKey: String?
    switch service {
    case "software.ark.release.ed25519":
        let key = Curve25519.Signing.PrivateKey()
        let pub = key.publicKey.rawRepresentation
        // Go's ed25519.PrivateKey encoding is the seed followed by the public key.
        value = (key.rawRepresentation + pub).base64EncodedData()
        publicKey = pub.base64EncodedString()
    case "software.ark.release.github":
        value = FileHandle.standardInput.readDataToEndOfFile()
    default:
        exit(2)
    }
    var reader: SecTrustedApplication?
    try check(SecTrustedApplicationCreateFromPath("/usr/bin/security", &reader))
    var access: SecAccess?
    try check(SecAccessCreate(service as CFString, [reader!] as CFArray, &access))
    let item: [String: Any] = [
        kSecClass as String: kSecClassGenericPassword,
        kSecAttrAccount as String: "ark",
        kSecAttrService as String: service,
        kSecValueData as String: value,
        kSecAttrAccess as String: access!,
        kSecUseKeychain as String: keychain!
    ]
    try check(SecItemAdd(item as CFDictionary, nil))
    if let publicKey = publicKey { print(publicKey) }
} catch {
    fputs("Could not store the Ark release key: \(error)\n", stderr)
    exit(1)
}
