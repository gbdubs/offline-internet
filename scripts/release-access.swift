// Inspect file-keychain ACLs without requesting secret data. Only the explicit
// setup command may grant trust, and only to these two macOS tools.
import Foundation
import Security

struct Problem: Error, CustomStringConvertible {
    let description: String
    init(_ message: String) { description = message }
}

func check(_ status: OSStatus) throws {
    if status != errSecSuccess { throw NSError(domain: NSOSStatusErrorDomain, code: Int(status)) }
}

func path(_ app: SecTrustedApplication) throws -> String {
    var data: CFData?
    try check(SecTrustedApplicationCopyData(app, &data))
    return String(decoding: (data! as Data).prefix { $0 != 0 }, as: UTF8.self)
}

// security(1) stores the partition list as a hex-encoded plist.
func partitions(_ description: CFString?) throws -> [String] {
    let hex = Array((description as String? ?? "").utf8)
    let invalid = Problem("Unrecognized partition list. No replacement was attempted.")
    guard !hex.isEmpty, hex.count % 2 == 0 else { throw invalid }
    var data = Data()
    for i in stride(from: 0, to: hex.count, by: 2) {
        guard let byte = UInt8(String(decoding: hex[i...i+1], as: UTF8.self), radix: 16) else { throw invalid }
        data.append(byte)
    }
    let plist = try PropertyListSerialization.propertyList(from: data, format: nil)
    guard let ids = (plist as? [String: Any])?["Partitions"] as? [String],
          ids.allSatisfy({ !$0.isEmpty && !$0.contains(",") }) else { throw invalid }
    return ids
}

struct Rule {
    let name: String
    let tool: String
    let operation: CFString
    let partition: String
    let match: [String: Any]
}

struct Plan {
    let item: SecKeychainItem
    let access: SecAccess
    let addTrust: Bool
    let partitionEdit: [String: String]?
}

func inspect(_ rule: Rule, _ keychain: SecKeychain, _ authorize: Bool) throws -> Plan {
    var query = rule.match
    query[kSecMatchSearchList as String] = [keychain]
    query[kSecMatchLimit as String] = kSecMatchLimitAll
    query[kSecReturnAttributes as String] = true
    query[kSecReturnRef as String] = true
    var result: CFTypeRef?
    try check(SecItemCopyMatching(query as CFDictionary, &result))
    guard let items = result as? [[String: Any]], items.count == 1,
          let ref = items[0][kSecValueRef as String] else {
        throw Problem("Expected exactly one \(rule.name) item in the Ark release keychain.")
    }
    let item = ref as! SecKeychainItem
    var access: SecAccess?
    try check(SecKeychainItemCopyAccess(item, &access))
    var entries: CFArray?
    try check(SecAccessCopyACLList(access!, &entries))
    var found = false, addTrust = false
    var ids: [String]?
    for entry in entries! as! [SecACL] {
        let ops = SecACLCopyAuthorizations(entry) as! [String]
        var apps: CFArray?
        var description: CFString?
        var selector = SecKeychainPromptSelector()
        try check(SecACLCopyContents(entry, &apps, &description, &selector))
        if ops.contains(kSecACLAuthorizationPartitionID as String) {
            guard ids == nil else { throw Problem("Ambiguous partition ACL for \(rule.name).") }
            ids = try partitions(description)
        }
        guard ops.contains(rule.operation as String) else { continue }
        guard !found, let apps else { throw Problem("Ambiguous or unrestricted \(rule.name) ACL.") }
        found = true
        var trusted = apps as! [SecTrustedApplication]
        if try !trusted.map(path).contains(rule.tool) {
            guard authorize else { throw Problem("\(rule.name) needs authorization for \(rule.tool).") }
            var tool: SecTrustedApplication?
            try check(SecTrustedApplicationCreateFromPath(rule.tool, &tool))
            trusted.append(tool!)
            try check(SecACLSetContents(entry, trusted as CFArray, description!, selector))
            addTrust = true
        }
    }
    guard found, let ids else { throw Problem("Missing access rules for \(rule.name).") }
    var edit: [String: String]?
    if !ids.contains(rule.partition) {
        guard authorize else { throw Problem("\(rule.name) needs a partition update for \(rule.tool).") }
        var fields = ["name": rule.name, "partitions": (ids + [rule.partition]).joined(separator: ",")]
        if rule.name == "signing" {
            guard let label = items[0][kSecAttrLabel as String] as? String, !label.isEmpty else {
                throw Problem("Cannot select the Ark signing key by label.")
            }
            fields["label"] = label
        }
        edit = fields
    }
    return Plan(item: item, access: access!, addTrust: addTrust, partitionEdit: edit)
}

func main() throws {
    let args = CommandLine.arguments
    guard args.count == 3, ["authorize", "check"].contains(args[1]),
          URL(fileURLWithPath: args[2]).lastPathComponent == "ark-release.keychain-db" else {
        throw Problem("Use scripts/release.py authorize or check.")
    }
    let authorize = args[1] == "authorize"
    try check(SecKeychainSetUserInteractionAllowed(authorize))
    var keychain: SecKeychain?
    try check(SecKeychainOpen(args[2], &keychain))
    // The caller verified the pinned Developer ID identity before invoking us.
    // Requiring a single private key prevents editing another identity.
    var rules = [Rule(name: "signing", tool: "/usr/bin/codesign", operation: kSecACLAuthorizationSign,
                      partition: "apple:", match: [kSecClass as String: kSecClassKey,
                                                  kSecAttrKeyClass as String: kSecAttrKeyClassPrivate])]
    for service in ["software.ark.release.ed25519", "software.ark.release.github"] {
        rules.append(Rule(name: service, tool: "/usr/bin/security", operation: kSecACLAuthorizationDecrypt,
                          partition: "apple-tool:", match: [kSecClass as String: kSecClassGenericPassword,
                          kSecAttrAccount as String: "ark", kSecAttrService as String: service]))
    }
    let plans = try rules.map { try inspect($0, keychain!, authorize) }
    if authorize {
        for plan in plans where plan.addTrust {
            try check(SecKeychainItemSetAccess(plan.item, plan.access))
        }
        // Apple's security tool takes the password directly in Terminal.
        let json = try JSONSerialization.data(withJSONObject: plans.compactMap { $0.partitionEdit })
        FileHandle.standardOutput.write(json)
    }
}

do { try main() } catch {
    fputs("Ark keychain access: \(error)\n", stderr)
    exit(1)
}
